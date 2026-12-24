package holos

import (
	"list"
	"strings"

	providerapps "go.holos.run/distro/holos/providers/apps"
)

// HolosAPI names holos-api (the Holos_API planning project), the Holos API
// server from the private holos-run/holos-api: one binary that serves the
// holos.api.v1 services of holos-run/api over ConnectRPC, gRPC and gRPC-Web,
// and MCP at /mcp, at https://holos-api.<ingressDomain>. It is a deployment
// provider of its own, holosAPI (components/providers.cue; interview Q20, Q22), with its own
// namespace, zone, gateway listener, certificate, Substrate identity, login
// audience and Keycloak clients.
//
// This file is the provider's shape, which the other components read. The
// component itself, components/holos-api/ with its onyx kinds, data service
// graphs and the config/ of holos-run/holos-api it vendors, is the garage
// site's own and private: its directory is the site directory's
// cue/components/holos-api/, which cmd/render --site-dir adds, and the
// registry marks it siteOnly (registry.cue), so the committed render holds
// none of it (docs/sites.md, A site's own component).
//
// The component is behind its cluster's pin, holosAPI (pins/<cluster>.cue):
// a cluster renders it only where the pin sets enabled, which needs the
// image's digest, and names holos-api in its components then
// (clusters.cue). Until then nothing of it renders but its Quay organization
// (registry, below), which the first image is pushed to, and every name it
// will take stays reserved (AllProviders, components/providers.cue).
HolosAPI: #HolosAPI

#HolosAPI: {
	providerapps.#Provider

	// pinned is whether the cluster pins holos-api at all, and enabled
	// whether its pin turns the component on: the cluster then names
	// holos-api (Takes, clusters.cue), whose image the pin's digest names.
	pinned: Cluster.pins.holosAPI != _|_
	enabled: [if pinned {Cluster.pins.holosAPI.enabled && Takes["holos-api"]}, false][0]

	// namespace holds the server, its ServiceAccount, the Organization
	// records and the platform's Kinds. It is the server's --api-namespace,
	// and the vendored config/ names it too: the admission policy's
	// holosAPINamespace and the RBAC's namespace (components/holos-api),
	// so the three move together.
	namespace: "holos-api"
	server:    "holos-api"
	// port is the server's one port, plain HTTP/1.1 and h2c, behind the
	// ingress gateway, which terminates TLS.
	port: 8080

	// host is the API's own name, on the shared HTTPS listener: the
	// ConnectRPC services, /mcp and its protected resource metadata.
	host: "\(server).\(IngressGateway.domain)"
	// url is the one URL clients use, and the MCP endpoint's resource: at
	// host, or at the public name once the cluster moves to it (PublicNames).
	url: IngressGateway.urls["holos-api"]

	// audience is the aud every token the server accepts carries
	// (--oidc-audience): the login and MCP clients add it with
	// spec.audiences, not ownAudience, which would make the audience the
	// client's own id (the review round of the Holos_API interview).
	audience: "holos-api"

	// registry is the private Quay organization the image is pushed to and
	// pulled from (Quay.organizations, components/quay.cue), on a cluster
	// that pins holos-api and runs Quay, whether or not the pin enables the
	// component, so the first image can be pushed before it is enabled.
	// holos-run/holos-api and its image are private: nothing here is
	// public. push writes and its credential goes to the management
	// project, for whoever pushes; pull reads, and its credential is the
	// server's imagePullSecret in namespace, delivered only once the
	// component is enabled, since the namespace is the component's.
	registry: {
		rendered:   pinned && Quay.enabled
		org:        "holos-api"
		repository: "holos-api"
		pushSecret: "\(org)-push"
		pullSecret: "\(org)-pull"
		if Quay.enabled {
			image: "\(Quay.host)/\(org)/\(repository)"
		}
	}

	// image is the pinned image, the tag kept for the reader and the index
	// digest that is pulled (pins/<cluster>.cue, holosAPI).
	if enabled {
		version: Cluster.pins.holosAPI.version
		image:   "\(registry.image):\(version)@\(Cluster.pins.holosAPI.digest)"
	}

	// config is the holos-run/holos-api commit whose config/ the component
	// vendors, unmodified, in vendor/<config>/ (components/holos-api,
	// vendor.sh): the api.holos.run CRDs, the writers' admission policy and
	// the server's RBAC.
	if pinned {
		config: Cluster.pins.holosAPI.config
	}

	// zone is the provider's own zone, <label>.<ingressDomain>, on a
	// listener of the ingress Gateway's own (IngressGateway.listeners), with
	// a wildcard certificate of its own (IngressGateway.providerZones,
	// PrivateCA.requesters). A stack's host is <stack>-<project>.<domain>
	// (#StackHost), one label under the zone, so the wildcard covers it. The
	// site's private zone already answers every name under the ingress
	// domain with the gateway (components/coredns, the site's DNS), so the
	// zone needs no record of its own. label is reserved (Projects.reserved)
	// on every cluster, since a claim named stacks would have the same zone.
	zone: {
		label:    "stacks"
		domain:   "\(label).\(IngressGateway.domain)"
		wildcard: "*.\(domain)"
		listener: IngressGateway.listeners.stacks
	}

	// #StackHost is a stack's host in the zone: <stack>-<project>, checked
	// to fit one DNS label of 63 characters, so the zone's wildcard covers
	// it. The server makes the host; the check is here for the render's own
	// use and as the rule the server keeps.
	#StackHost: {
		// A stack's name may not start the bucket endpoint's label
		// (buckets.endpoint), whose host would then be the stack's.
		stack:   providerapps.#DNSLabel & !~"^\(buckets.endpointPrefix)(-|$)"
		project: providerapps.#DNSLabel
		label:   "\(stack)-\(project)" & strings.MaxRunes(63)
		out:     "\(label).\(zone.domain)"
	}

	// principal is the server's ServiceAccount as Substrate's access
	// policies write a member. A claim that opts in (#Project.holosAPI)
	// makes it editor of the claim's atespace and of no other.
	principal: "user:system:serviceaccount:\(namespace):\(server)"

	// spiffeID is the SPIFFE ID of the server's pod certificate from
	// Substrate's pod identity signer, which the substrate component puts on
	// the router's allowed list (ProviderPlatforms), for the request path of
	// the stacks (gate-sleep-and-wake-previews-on-the-request-path).
	spiffeID: "spiffe://\(Substrate.trustDomain)/ns/\(namespace)/sa/\(server)"

	// clients are the Keycloak clients holos-controller makes in the realm
	// for the API (components/holos-api). login and mcp are public, each
	// adding the audience to its access tokens:
	//
	//   - login, `holos api login`: the device grant alone, no redirect.
	//   - mcp, the one client MCP clients sign in with: the authorization
	//     code flow with PKCE. An MCP client gets it by registering itself
	//     (registration, below). Anonymous registration in Keycloak itself
	//     stays off, and Keycloak ignores the RFC 8707 resource parameter,
	//     so a client it made would have no way to the API's audience.
	//
	// gate is the stacks' sign-in gate's, the one confidential client, whose
	// tokens carry its own ID as their audience in place of the API's
	// (gate, below).
	clients: {
		login: "holos-api-login"
		mcp:   "holos-api-mcp"
		// mcpRedirects are the MCP client's redirect URIs: loopback, as RFC
		// 8252 has a native client's. TODO(holos-api): check on marina
		// that Keycloak accepts any port on these for the MCP clients in
		// use, and narrow them once one is chosen.
		// Where the cluster's second Gateway is open, also the callback of
		// Claude's hosted apps, Cowork's and Desktop's, whole.
		mcpRedirects: [
			"http://127.0.0.1/*",
			"http://localhost/*",
			if PublicNames.open {"https://claude.ai/api/mcp/auth_callback"},
		]
		lifespan: "1h"
		// gate, the stacks' sign-in gate (HolosAPI.gate), is confidential.
		gate: "holos-api-gate"
	}

	// registration is the server's client registration endpoint (RFC 7591),
	// which gives every MCP client clients.mcp and refuses a redirect URI
	// that clients.mcpRedirects does not have. An MCP client finds the
	// endpoint in the issuer's metadata, which names keycloakPath on
	// Keycloak's host, so two routes of components/holos-api send that one
	// path here, one for each Gateway. Nobody types a client ID, and an
	// anonymous caller makes nothing in Keycloak.
	registration: {
		path:         "/oauth/register"
		keycloakPath: "/realms/\(Keycloak.realm)/clients-registrations/openid-connect"
	}

	// oidc is how the server reads a token, so the SubjectAccessReview it
	// asks names the caller as the API server knows them through
	// holos-authenticator (PlatformAuthenticator): the user from the same
	// claim with the same prefix, and each group as the authenticator
	// forwards it, so a RoleBinding to a project role's group
	// (components/project) matches. allowedGroups are the groups kept by
	// name: the platform's owners, who hold admin in the server's own
	// namespace. projectGroups keeps also the group of every role
	// (#ProjectRoles) of every project whose namespace is on the cluster when
	// a request arrives, --oidc-project-groups, however the project was
	// claimed: in Git, as an App or through the console. The server reads the
	// namespaces, so a new project needs no new render and no restart, and it
	// drops a group of any other form. The site's component passes both
	// flags; the pinned image takes the second from holos-run/holos-api
	// #32 on.
	//
	// The server does not lowercase a name as the authenticator does
	// (oidcNames): a group is a path of lowercase names already, and only a
	// group is bound.
	oidc: {
		issuer:         Keycloak.issuer
		usernameClaim:  PlatformAuthenticator.usernameClaim
		usernamePrefix: PlatformAuthenticator.usernamePrefix
		groupsClaim:    Keycloak.groupsClaim
		groupsPrefix:   PlatformAuthenticator.oidcNames.group
		allowedGroups: [Keycloak.groups.owners.path]
		projectGroups: true
	}

	// group and resources are the API's: every check is a verb on
	// <resource>/api in group (internal/authz of holos-run/holos-api), a
	// virtual subresource no object has. roles are the ClusterRoles that
	// grant them, by the project role that holds each: a claim's owners get
	// admin, its editors editor and its viewers viewer, in the claim's
	// namespace (components/project), capped at the claim's ownerAccess.
	// organizations are checked in namespace, where the platform's owners
	// hold admin. capabilities/api lets each member read what the cluster
	// says to their project of a capability. No role grants capabilities
	// itself: the object holds the list of the projects it is limited to.
	group: "api.holos.run"
	let Sites = [if staticSites.installed {"staticsites"}]
	resources: {
		read: list.Concat([["organizations", "projects", "kinds", "capabilities", "layers", "stacks", "buckets", "postgresinstances", "valkeyinstances"], Sites])
		// write are the resources an editor makes and deletes in a project.
		write: list.Concat([["layers", "stacks", "buckets", "postgresinstances", "valkeyinstances"], Sites])
		// admin are the ones only an admin changes: a project's parent and
		// a project's own kinds, and organizations.
		admin: ["organizations", "projects", "kinds"]
	}
	roles: {
		viewer: "holos-api-viewer"
		editor: "holos-api-editor"
		admin:  "holos-api-admin"
	}
	// #RoleOf is the API role a project role holds, capped at the claim's
	// ownerAccess as #ProjectRoleAccess caps the namespace roles.
	#RoleOf: {
		ownerAccess: "admin" | "edit" | "view"
		let Owner = {admin: "admin", edit: "editor", view: "viewer"}[ownerAccess]
		owner: Owner
		editor: {admin: "editor", editor: "editor", viewer: "viewer"}[Owner]
		viewer: "viewer"
	}

	// platform is what the platform gives holos-api, as the provider
	// interface names it (#Platform, providers/apps):
	//
	//   - gateway: the zone's listener and label (zone);
	//   - namespace: the server's own, whose routes alone the zone's
	//     listener admits;
	//   - login: the audience every token it accepts carries;
	//   - substrate: its principal, editor of each opted-in claim's
	//     atespace, and its pod certificate's SPIFFE ID on the router's
	//     allowed list.
	//
	// No appNamespaces: a stack runs in its project's namespace, which the
	// claim makes. Its kinds are api.holos.run Kinds, which the provider
	// interface does not know.
	let Namespace = namespace
	let Audience = audience
	let Principal = principal
	let SpiffeID = spiffeID
	let Zone = zone
	platform: {
		gateway: {
			listener: Zone.listener
			zone:     Zone.label
		}
		namespace: Namespace
		login: audience: Audience
		substrate: {
			principal: Principal
			identity:  SpiffeID
		}
	}

	// dataServices are the graphs of the API's own Postgres and Valkey
	// instances (Holos_API, managed-postgres-and-valkey-on-namespaced-graphs,
	// interview Q21, Q22): KRO ResourceGraphDefinitions the holos-api
	// component renders (components/holos-api, graphs.cue), new and owned
	// by holos-api.
	//
	// A data service is a record, a PostgresInstance or a ValkeyInstance of
	// api.holos.run in the project's namespace, from holos-api's CRDs, and a
	// graph instance beside it, a PostgresInstanceGraph or a
	// ValkeyInstanceGraph, of the kind the definition makes KRO generate.
	// KRO cannot take the record's kind as a definition's schema: it
	// generates the CRD of the kind a definition names, which would replace
	// holos-api's CRD, its validation and the status the API reads. So
	// holos-api writes the graph instance, owned by the record, and copies
	// the graph's state into the record's status (api/v1alpha1/graph.go of
	// holos-run/holos-api, the contract). The graphs' kinds are in
	// api.holos.run too, so the writers' policy of the group (components/
	// holos-api) lets holos-api, KRO and the garbage collector alone write
	// them.
	//
	// A graph's name is a prefix and 16 hex digits of the SHA-256 of its
	// project and ID, which holos-api makes, so each child, named for the
	// graph, is unique on the cluster. Each instance has its own CA and
	// serves TLS alone, with its own credentials: the egress gateway that
	// carries every actor's egress passes a data service's DENY, so TLS and
	// credentials, not the network, keep one project's actors out of
	// another's data. Postgres and Valkey run as pods in the project's
	// namespace (interview Q6).
	//
	// enabled is where the pin enables holos-api and names both images.
	let Enabled = enabled
	dataServices: {
		enabled: [if Enabled {Cluster.pins.holosAPI.postgresql != _|_ && Cluster.pins.holosAPI.valkey != _|_}, false][0]
		group:   "api.holos.run"
		version: "v1alpha1"
		// layerLabel names the layer that holds a record, which holos-api
		// copies onto the graph, and the graph onto its children.
		layerLabel: "api.holos.run/layer"
		// hashPattern is the part of a graph's name after its prefix.
		hashPattern: "[0-9a-f]{16}"

		postgres: {
			kind:       "PostgresInstanceGraph"
			plural:     "postgresinstancegraphs"
			definition: "holos-api-postgres-instance"
			prefix:     "pg-"
			port:       5432
			// owner and database are the role and the database each
			// instance is made with.
			owner:    "app"
			database: "app"
			if enabled {
				image:        "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.holosAPI.postgresql)"
				majorVersion: strings.Split(Cluster.pins.holosAPI.postgresql, ".")[0]
			}
		}
		valkey: {
			kind:       "ValkeyInstanceGraph"
			plural:     "valkeyinstancegraphs"
			definition: "holos-api-valkey-instance"
			prefix:     "vk-"
			port:       6379
			username:   "default"
			// The valkey user of the alpine image.
			uid: 999
			if enabled {
				image:        "docker.io/valkey/valkey:\(Cluster.pins.holosAPI.valkey.version)@\(Cluster.pins.holosAPI.valkey.digest)"
				majorVersion: strings.Split(Cluster.pins.holosAPI.valkey.version, ".")[0]
			}
		}

		kinds: [postgres.kind, valkey.kind]
		crds: [for X in [postgres, valkey] {"\(X.plural).\(group)"}]
	}

	// claude is the platform's Claude kinds (Holos_API, "Claude as a Holos
	// API stack that orchestrates kagent"), where stacks are on, the pin
	// says the image serves graph-backed kinds (holosAPI.claude,
	// pins/<cluster>.cue) and the cluster takes kagent. The Holos API
	// composes and kagent runs: each is a graph-backed Kind in namespace,
	// whose layers or stacks holos-api makes as instances of a graph kind in
	// the project's namespace, which a KRO ResourceGraphDefinition of the
	// component expands into kagent's objects there (components/holos-api,
	// claude.cue; docs/claude-agent-stack.md):
	//
	//   - claude-tools, a layer of role tools: the ModelConfig, which names the
	//     cluster's model gateway and no key (ModelConfigs), so a cluster with
	//     these kinds needs agentgateway; the EgressPolicies to GitHub, and the
	//     credential provider's Role on the Secret they name, from instances of
	//     ClaudeToolsGraph;
	//   - claude-workspace, a layer of role workspace: the Harness, the
	//     Claude harness image with the repository, the base branch, the
	//     developer, the run mode and the planning root in its environment,
	//     from instances of ClaudeWorkspaceGraph;
	//   - claude-agent, a stack on a tools and a workspace layer: the Agent,
	//     with the item agent's prompt, and its A2A front, whose Service is
	//     the stack's endpoint, from instances of ClaudeAgentGraph. It gives
	//     dependents no secret yet: they would need a token kagent accepts,
	//     which is later work.
	//
	// The kinds' names are the graph kinds' holos-api's ClusterRole lists
	// (config/rbac): claudetoolsgraphs, claudeworkspacegraphs and
	// claudeagentgraphs. The agents run only in a claim kagent watches
	// (Kagent.claims): elsewhere kagent reconciles none of them.
	claude: {
		enabled: [if Stacks.enabled if Cluster.pins.holosAPI.claude != _|_ {Cluster.pins.holosAPI.claude && Takes.kagent}, false][0]
		group:   "api.holos.run"
		version: "v1alpha1"
		// stackLabel names the stack that holds a graph, which holos-api
		// puts on a stack's graph as layerLabel names a layer's.
		stackLabel: "api.holos.run/stack"

		tools: {
			name:       "claude-tools"
			role:       "tools"
			kind:       "ClaudeToolsGraph"
			plural:     "claudetoolsgraphs"
			definition: "holos-api-claude-tools"
		}
		workspace: {
			name:       "claude-workspace"
			role:       "workspace"
			kind:       "ClaudeWorkspaceGraph"
			plural:     "claudeworkspacegraphs"
			definition: "holos-api-claude-workspace"
		}
		agent: {
			name:       "claude-agent"
			role:       "agent"
			kind:       "ClaudeAgentGraph"
			plural:     "claudeagentgraphs"
			definition: "holos-api-claude-agent"
			// port is the A2A front's Service's port, which the endpoint
			// names.
			port: 80
		}

		kinds: [for X in [tools, workspace, agent] {X.kind}]
		crds: [for X in [tools, workspace, agent] {"\(X.plural).\(group)"}]
	}

	// graphs are the graph kinds the component's definitions make, the data
	// services' and the Claude kinds', where either is on, and the write
	// guard of their children (KRO.guard.holosAPI): guard and
	// kindsGuard are its policies' names.
	graphs: {
		enabled: dataServices.enabled || claude.enabled
		kinds: list.Concat([if dataServices.enabled {dataServices.kinds}, if claude.enabled {claude.kinds}])
		crds: list.Concat([if dataServices.enabled {dataServices.crds}, if claude.enabled {claude.crds}])
		guard:      "\(KRO.release)-holos-api-guard"
		kindsGuard: "\(KRO.release)-holos-api-kinds-guard"
	}

	// buckets is what the server needs to serve buckets
	// (buckets-on-a-rustfs-actor-per-project): one RustFS for each project,
	// a Substrate actor named rustfs in the project's atespace, which the
	// first Bucket of the project makes through Substrate's Control API, and
	// whose IAM API the server calls through Substrate's router. Only where
	// the pin enables holos-api, the cluster runs Substrate and the pin names
	// the RustFS image (holosAPI.rustfs, pins/<cluster>.cue); otherwise the
	// server takes no --rustfs-image and CreateBucket is UNIMPLEMENTED.
	//
	//   - substrate: the Control API, with the pod's own ServiceAccount
	//     token of the API's audience (Substrate.api.audience) and the
	//     servicedns signer's live trust bundle, which the API server's
	//     certificate chains to, both in substrate.dir. The API server's
	//     NetworkPolicy admits the pod by its namespace's label
	//     (Substrate.api.access, on the namespace).
	//   - router: Substrate's router, with the pod certificate from the pod
	//     identity signer, whose SPIFFE ID (spiffeID) is on the router's
	//     allowed list, and the servicedns signer's live trust bundle, which
	//     the router's certificate chains to, both in router.dir. The
	//     router's NetworkPolicy admits any source.
	//   - image: the RustFS image by digest, of the platform's own RustFS
	//     release (pins rustfs.version), which the pin must name.
	//   - endpoint: the S3 endpoint a bucket's connection Secret carries, as
	//     AWS_ENDPOINT_URL_S3, with {project} the project's ID. The router
	//     is no such endpoint: an S3 client cannot set the ate-target-actor
	//     header it routes on. The name is s3-<project> in the provider's
	//     zone, under its wildcard certificate and on its listener, which
	//     admits only this namespace's routes: the server, or a route of
	//     its own here, is to answer it and forward to the project's rustfs
	//     through the router (actors, below). Where the actor plane is off
	//     nothing answers the name, though the site's DNS already resolves
	//     it to the ingress gateway. A stack may not take the prefix as its
	//     name (#StackHost).
	buckets: {
		enabled: [if Enabled && Takes.substrate {Cluster.pins.holosAPI.rustfs != _|_}, false][0]

		substrate: {
			address:   "\(Substrate.api.host):\(Substrate.api.port)"
			dir:       "/var/run/ate/api"
			tokenFile: "token"
			caFile:    "ca.pem"
			token:     "\(dir)/\(tokenFile)"
			ca:        "\(dir)/\(caFile)"
		}
		router: {
			address:        "\(Substrate.router.host):\(Substrate.router.port)"
			dir:            "/var/run/ate/router"
			credentialFile: "credential-bundle.pem"
			caFile:         "router-ca.pem"
			credential:     "\(dir)/\(credentialFile)"
			ca:             "\(dir)/\(caFile)"
		}

		endpointPrefix: "s3"
		endpoint:       "https://\(endpointPrefix)-{project}.\(zone.domain)"

		if enabled {
			let Pin = Cluster.pins.holosAPI.rustfs
			version: Pin.version & Cluster.pins.rustfs.version
			image:   "docker.io/rustfs/rustfs:\(version)@\(Pin.digest)"
		}
	}

	// actors is what the actors holos-api makes need to reach one another
	// and the outside (Holos_API, egress-stack-routing-and-credentials-for-
	// actors), where buckets are on and the pin says the image serves it
	// (holosAPI.actorPlane, pins/<cluster>.cue):
	//
	//   - The actor plane, a second port of the server, port. Each actor
	//     that serves others in its project gets an in-project name, a
	//     Service the server keeps in namespace, <actor>-<project>.
	//     <namespace>.svc.<clusterDomain>, selecting the server's pods; the
	//     plane forwards a request on it through the router to the actor,
	//     when it carries the sender's actor JWT from Substrate's issuer
	//     and the sender is of the same project. The server writes the
	//     egress rule that has the gateway set that JWT, so an actor reaches
	//     its project's RustFS, and later its OpenSearch, by name, over
	//     plain HTTP inside the cluster, and no other project's.
	//   - The bucket endpoint, buckets.endpoint: a route on the zone's
	//     listener for s3-<claim> of each claim that opts in (claims), to
	//     the plane, which forwards it to the claim's RustFS with no JWT,
	//     since RustFS checks the S3 signature. It is for people and pods
	//     outside Substrate.
	//   - Egress: the server turns a kind's egress allow list into each
	//     actor's Substrate egress policy, with an https rule for each
	//     credential's host and the egress gateway's trust bundle mounted
	//     in the actor (SSL_CERT_FILE, REQUESTS_CA_BUNDLE and their kin).
	//   - credentials: the server is a credential provider of the egress
	//     gateway (components/substrate), gRPC over mutual TLS on
	//     credentials.port, with a serving certificate from the servicedns
	//     signer, which the gateway trusts for every provider, and the pod
	//     identity signer's bundle, which the gateway's certificate chains
	//     to. URIs ate-secret://<provider>/<project>/<credential>. It gives
	//     a value only to the gateway, for an actor of the URI's project
	//     whose current egress policy sends it to the credential's one host
	//     and header alone and has held that version for settleSeconds,
	//     more than the gateway's policy cache (10 s) and fetch timeout
	//     (4 s). Each credential is a platform secret the cluster holds
	//     (providers.holosAPI.credentials, clusters.cue), copied into
	//     namespace as credential-<name> by an ExternalSecret through a
	//     store that may read those alone; the server's Role already reads
	//     Secrets in namespace, and no claim can.
	let Buckets = buckets
	let Namespace2 = namespace
	let Server = server
	actors: {
		enabled: [if Buckets.enabled {Cluster.pins.holosAPI.actorPlane != _|_ && Cluster.pins.holosAPI.actorPlane}, false][0]
		port: 8081
		// service is the plane's own Service, which the bucket
		// endpoints' routes send to, port 80 to port.
		service:       "\(Server)-actors"
		clusterDomain: Cluster.network.dnsDomain
		issuer:        Substrate.issuer
		// podSelector is the server's pods' labels, which each in-project
		// name's Service selects.
		podSelector: "app.kubernetes.io/name=\(Server)"
		// claims are the claims that opt in, whose bucket endpoint is
		// routed.
		claims: list.SortStrings([for NAME, P in clusterProjects[Cluster.name] if P.holosAPI {NAME}])
		// No AuthorizationPolicy narrows who reaches the plane's port or
		// the credentials port: Substrate's egress gateway, the one caller
		// of both, is shared with every other actor, and this
		// work does not put it in the mesh (interview Q22). Both ports are
		// reachable in the cluster; the plane checks each request's actor
		// JWT, and the credential provider the gateway's exact pod identity
		// certificate.
		// The server names an in-project Service by a hash in place of
		// <actor>-<project> whenever that would start with holos-api, so
		// no in-project name takes a Service the render makes here.
		reservedServicePrefix: Server

		credentials: {
			provider:       "holos-api"
			port:           8443
			service:        "\(Server)-credentials"
			host:           "\(service).\(Namespace2).svc"
			address:        "\(host):\(port)"
			gatewayID:      "spiffe://\(Substrate.trustDomain)/ns/\(Substrate.namespace)/sa/atenet-egress"
			settleSeconds:  int & >14 | *30
			dir:            "/var/run/ate/credentials"
			credentialFile: "credential-bundle.pem"
			clientCAFile:   "client-ca.pem"
			store:          "platform"
			// platformSecrets are the platform secrets holos-api may give
			// as credentials, by name: the key of the value in the
			// platform secret, the one host it goes to and the header it
			// replaces, with its prefix. projects are the projects whose
			// actors may be given it (providers.holosAPI.credentials,
			// clusters.cue); the server refuses every other.
			platformSecrets: [string]: {
				key:    string
				host:   string
				header: string
				prefix: string | *""
			}
			projects: [N=string]: [...string]
			for N, P in Cluster.providers.holosAPI.credentials {projects: (N): P}
			platformSecrets: "anthropic-api-key": {
				key:    "ANTHROPIC_API_KEY"
				host:   "api.anthropic.com"
				header: "x-api-key"
			}
			// held are those the cluster holds, sorted.
			held: list.SortStrings([for N, _ in Cluster.providers.holosAPI.credentials if platformSecrets[N] != _|_ {N}])
			// #Secret is a credential's copy in namespace.
			#Secret: {
				name: string
				out:  "credential-\(name)"
			}
		}
	}

	// layers is what the server needs to serve layers that stacks share
	// (Holos_API, stacks-as-ordered-layers), where the actor plane is on
	// and the pin says the image serves them (holosAPI.layers,
	// pins/<cluster>.cue). A layer's containers run in one Substrate actor,
	// layer-<layer>, in the project's atespace; its in-project name and its
	// egress go through the actor plane (actors), and its data services are
	// the graphs' (dataServices) and the project's RustFS (buckets).
	//
	//   - registries: the prefixes every image of a layer must start with,
	//     the server's --layer-image-registry. They are the registries of
	//     the platform's layer kinds (components/holos-api, onyx.cue), and
	//     cue vet refuses a kind's image under none of them.
	//   - workerLogs: the grant to read the logs of Substrate's worker pods,
	//     which hold every actor's output, for a kind whose readiness is a
	//     log match and for StreamLayerLogs: holos-api's ClusterRole
	//     holos-api-worker-logs (config/rbac), bound by a RoleBinding in the
	//     workers' namespace alone. It reads every tenant's actors' output
	//     there. The
	//     worker pods have one container, worker, so the server takes no
	//     --worker-log-container.
	//   - kinds: the platform's layer kinds, Kinds in namespace, which Argo
	//     CD syncs, and which the writers' policy lets it write there alone.
	let Actors = actors
	layers: {
		enabled: [if Actors.enabled {Cluster.pins.holosAPI.layers != _|_ && Cluster.pins.holosAPI.layers}, false][0]
		registries: ["ghcr.io/holos-run/", "docker.io/opensearchproject/", "docker.io/onyxdotapp/"]
		workerLogs: {
			namespace: Substrate.workerPool.namespace
			role:      "\(Server)-worker-logs"
		}
	}

	// stacks is what the server needs to serve stacks (Holos_API,
	// stacks-as-ordered-layers), where layers are on and the pin says the
	// image serves them (holosAPI.stacks, pins/<cluster>.cue). A stack's
	// containers run in one Substrate actor, stack-<stack>, in the
	// project's atespace, on the layers it lists; its images come from
	// layers.registries, as a layer's do.
	//
	//   - domain: the server's --stack-domain, the zone (zone.domain). A
	//     stack's URI is https://<stack>-<project>.<domain> (#StackHost),
	//     which the server claims with a Lease, host-<stack>-<project>, in
	//     namespace, so no two stacks take one host.
	//   - route: an HTTPRoute of the zone's wildcard on the zone's listener
	//     to the actor plane, which takes every host of the zone that no
	//     bucket endpoint's route names (Gateway API prefers the exact
	//     host). Until the request path that gates and wakes a stack lands,
	//     the plane answers a stack's host 404.
	//   - kinds: the platform's stack kinds, Kinds in namespace (onyx-app,
	//     components/holos-api, onyx.cue).
	let Layers = layers
	stacks: {
		enabled: [if Layers.enabled {Cluster.pins.holosAPI.stacks != _|_ && Cluster.pins.holosAPI.stacks}, false][0]
		domain: Zone.domain
		route:  "\(Server)-stacks"
	}

	// shim is what keeps Substrate's shim (components/substrate-shim) off
	// holos-api's actors, whose per-actor names,
	// <actor>.<project>.ate.<domain>, would otherwise reach a stack's app
	// port past the gate, with any X-Auth-Request-Email, and a layer, which
	// holds a data service owner's credentials, and a static site's page past
	// the gate too. Every actor holos-api makes is named stack-<stack>,
	// layer-<layer> or site-<site>. Istio matches a host by a
	// prefix or a suffix, never both, so two things keep them off:
	//
	//   - The ALLOW rule of each claim whose atespace holos-api edits
	//     (atespaces, components/project, claim.cue) names these as notHosts
	//     beside the claim's hosts.
	//   - policy, a DENY on the shim's Gateway, where stacks are on, of
	//     every host with these prefixes, in any atespace: holos-api takes
	//     the prefixes in the shim. No actor of the platform's own atespaces is named
	//     so.
	shim: {
		hosts: ["stack-*", "layer-*", "site-*"]
		policy: "\(Server)-actors-deny"
	}

	// gate is the stacks' request path (Holos_API,
	// gate-sleep-and-wake-previews-on-the-request-path), where stacks are on
	// and the pin says the image serves it (holosAPI.gate,
	// pins/<cluster>.cue): the server answers every host of the zone that
	// the stacks' route sends it, on the actor plane, and is the only way
	// from outside Substrate to a stack's actor.
	//
	//   - client: a confidential Keycloak client of the gate's own, which
	//     holos-controller makes, with the authorization code flow, whose
	//     one redirect URI is callback, on the sign-in host, since Keycloak
	//     takes no wildcard in a redirect URI's host. The server sends PKCE
	//     too. ownAudience with full scope off makes its access tokens' aud
	//     the client's ID alone, which the server checks, so a gate token is
	//     no credential for the API, nor an API token one for the gate. Its
	//     access token lives lifespan, after which the server refreshes it,
	//     and so the person's groups. holos-controller writes the secret
	//     once into the Secret secret here; the server reads it from the
	//     mount and answers sign-ins 503 until it is there.
	//   - sessionKeys: a Secret the platform generates once
	//     (#GeneratedSecret), two random keys of 64 letters and digits:
	//     current, which seals and opens the gate's cookies, and previous,
	//     which only opens them, so a rotation by hand that writes the old
	//     current as previous keeps the sessions. They are no secret of
	//     Keycloak's, so the client's secret opens no session.
	//   - signinLabel: the sign-in host's label under the zone, with no
	//     dash, so no stack's <stack>-<project> (#StackHost) takes it.
	//   - idleTimeout: how long a stack's actor runs with no request
	//     before the server suspends it, and a layer's actor with no awake
	//     stack that lists it; wakeTimeout: how long a request to a
	//     sleeping stack is held while it wakes.
	//
	// A person needs a role in the stack's project (get on stacks/api, the
	// API's viewer role and up) and a verified email. The server sets
	// X-Auth-Request-Email, -User and -Preferred-Username on what it
	// forwards, after it strips every client copy, as onyx-app's kind reads
	// them (onyx.cue).
	let Stacks = stacks
	let Clients = clients
	gate: {
		enabled: [if Stacks.enabled if Cluster.pins.holosAPI.gate != _|_ {Cluster.pins.holosAPI.gate}, false][0]
		client:      Clients.gate
		lifespan:    "5m"
		signinLabel: "signin" & !~"-"
		host:        "\(signinLabel).\(Zone.domain)"
		callback:    "https://\(host)/oauth2/callback"
		secret: {
			name: "\(Server)-gate-client"
			key:  "client-secret"
		}
		sessionKeys: {
			name: "\(Server)-gate-session-keys"
			keys: ["current", "previous"]
			dir: "/var/run/holos-api/gate-session-keys"
		}
		dir:         "/var/run/holos-api/gate"
		idleTimeout: "5m"
		wakeTimeout: "2m"
	}

	// staticSites is what the platform installs for static sites (the
	// Static_Sites planning project), where the gate is on and the pin names
	// the site server's image (holosAPI.staticSites, pins/<cluster>.cue). A
	// site's page is served by one Substrate actor, site-<site>, in the
	// project's atespace, at https://<site>.<project>.<zone.domain>
	// (interview Q5a), through the gate alone:
	//
	//   - zone: a zone of its own, sites.<ingressDomain>. Its label is
	//     reserved on every cluster (Projects.reserved), as is the sign-in
	//     host's, whose name under the zone would be a project's.
	//   - #Project is one project's part of the zone, *.<project>.<zone>, a
	//     listener on the ingress Gateway, a wildcard certificate and a route
	//     to the actor plane, which the claim's own Application renders
	//     (components/project, claim.cue), as it does the claim's zone. A
	//     project has a DNS level of its own, which the cookies that its pages
	//     share are kept for (pageData).
	//   - signin: the zone's sign-in host, with a listener and a certificate
	//     of its own on the ingress Gateway (components/ingress-gateway), and
	//     the gate's client's second redirect URI.
	//   - projects: every claim on the cluster (interview Q6), opted in to the
	//     Holos API's stacks or not. holos-api edits each one's atespace
	//     (atespaces), since it makes the sites' actors there.
	//   - image: the site server's, from a public repository of the cluster's
	//     Quay (registry), since Substrate's workers pull with no credential.
	//   - key: the Secret of the credential holos-api alone holds and sends
	//     with a page, so nothing else that finds an actor can write to it.
	//   - pageData: the projects whose pages may keep data in the browser
	//     (providers.holosAPI.sitePageData, clusters.cue), each a flag of
	//     holos-api's.
	//   - offered: whether the platform's owner registered the capability
	//     (providers.holosAPI.capabilities, clusters.cue), the Capability
	//     object holos-api needs to create or publish a site.
	let HAP = [if gate.enabled {Cluster.pins.holosAPI}, {}][0]

	// capabilities are the specs of the Capability objects of the namespace,
	// by name: what the platform's owner offers on the cluster
	// (providers.holosAPI.capabilities, clusters.cue), and for static-sites
	// the words, the resource, and how the console lists and shares a site,
	// which are the same on every cluster unless it says its own, and for
	// telemetry the words and the commands (TelemetryReader).
	capabilities: {
		if enabled {
			for ID, C in Cluster.providers.holosAPI.capabilities {(ID): (#CapabilitySpecOf & {in: C}).out}
			if TelemetryReader.enabled {(TelemetryReader.capability): TelemetryReader.spec}
			if staticSites.offered {
				"static-sites": {
					displayName: *"Static sites" | string
					description: *"Publish a site at a private address that the project's people, and the people they add, can open." | string
					category:    *"publishing" | string
					resources: [{group: "api.holos.run", resource: "staticsites"}]
					lists: *[{
						group:    "api.holos.run"
						resource: "staticsites"
						columns: [
							{label: "Site", path: "metadata.name", linkPath: "status.uri", format: "Text"},
							{label: "Address", path: "status.uri", linkPath: "status.uri", format: "Text"},
							{label: "State", path: "status.state", format: "Text"},
							{label: "Published by", path: "status.page.publisher", format: "Text"},
							{label: "Published", path: "status.page.publishTime", format: "Time"},
							{label: "Shared with", path: "spec.viewers", format: "Count"},
							{label: "Shared for a time", path: "spec.temporaryViewers", format: "Count"},
						]
					}] | [...]
					forms: *[{
						name:     "share"
						title:    "Share a site"
						group:    "api.holos.run"
						resource: "staticsites"
						action:   "Change"
						fields: [{
							label: "Email addresses"
							help:  "Who can open the site besides the members of the project. Each person needs an account on the platform with this address. No invitation is sent, so send them the site's address."
							input: "EmailList"
							path:  "spec.viewers"
						}]
					}] | [...]
				}
			}
		}
	}

	staticSites: {
		installed:  HAP.staticSites != _|_
		capability: "static-sites"
		offered:    installed && Cluster.providers.holosAPI.capabilities[capability] != _|_

		pageData: Cluster.providers.holosAPI.sitePageData

		zone: {
			label:  "sites"
			domain: "\(label).\(IngressGateway.domain)"
		}
		signin: {
			label:       gate.signinLabel
			host:        "\(label).\(zone.domain)"
			callback:    "https://\(host)/oauth2/callback"
			listener:    IngressGateway.listeners.sites
			certificate: "\(listener)-signin"
		}
		projects: {
			if installed {
				for NAME, _ in clusterProjects[Cluster.name] {(NAME): true}
			}
		}

		// #Project is a project's part of the zone (IngressGateway.#ProjectZone),
		// which goes to the actor plane, where the gate answers every host of
		// the zone. holos-api finds the projects to check by the route's label.
		#Project: IngressGateway.#ProjectZone & {
			name: string
			listener: "name": "sites"
			domain:    SitesDomain
			namespace: Namespace
			service:   Actors.service
			route: labels: "api.holos.run/static-sites-project": name
		}
		let SitesDomain = zone.domain

		// allowedRoutes admits HTTPRoutes of holos-api's namespace alone, so
		// no claim takes a site's name.
		allowedRoutes: (IngressGateway.#RoutesOf & {namespace: Namespace}).out

		registry: {
			repository: "static-site-server"
			if Quay.enabled {
				image: "\(Quay.host)/\(registryOrg)/\(repository)"
			}
		}
		if installed {
			version: HAP.staticSites.version
			image:   "\(registry.image):\(version)@\(HAP.staticSites.digest)"
		}
		key: {
			name: "\(Server)-site-key"
			key:  "key"
			dir:  "/var/run/holos-api/site-key"
		}
	}
	let registryOrg = registry.org

	// atespaces are the claims whose atespace holos-api edits, by name:
	// those that opt in to its stacks (#Project.holosAPI), and, where static
	// sites are installed, every claim (staticSites.projects).
	atespaces: {
		if enabled {
			for NAME, P in clusterProjects[Cluster.name] if P.holosAPI {(NAME): true}
		}
		staticSites.projects
	}

	labels: {}
}

// holos-api's entry in KRO's guard, where it renders graphs, the data
// services' or the Claude kinds' (HolosAPI.graphs): the holos-api component
// renders the guard of their children, so KRO's child guard leaves them to it
// (components/kro). Its compositions' children are in the namespace of their
// graph, a project's, and none in holos-api's own namespace, so the entry
// names no platform resources.
if HolosAPI.graphs.enabled {
	KRO: guard: holosAPI: {
		component:   "holos-api"
		policy:      HolosAPI.graphs.guard
		kindsPolicy: HolosAPI.graphs.kindsGuard
		group:       HolosAPI.dataServices.group & HolosAPI.claude.group
		kinds:       HolosAPI.graphs.kinds
		platformResources: []
		crds: HolosAPI.graphs.crds
		// The data service graphs' ServiceAccount, and the Valkey graph's
		// StatefulSet, which the site's holos-api component renders the
		// guard of (KRO.ownedChildren), and their Certificates and the Valkey
		// graph's AuthorizationPolicy, where a ProjectRoot owns them too. The Claude graphs write none of them.
		if HolosAPI.dataServices.enabled {
			holds: {
				"": ["serviceaccounts"]
				apps: ["statefulsets"]
				if ProjectRoot.sites.enabled {"cert-manager.io": ["certificates"]}
				if ProjectRoot.enabled {"security.istio.io": ["authorizationpolicies"]}
			}
		}
	}
}
