package holos

import (
	"list"

	providerapps "go.holos.run/distro/holos/providers/apps"
)

// HolosAPI names holos-api (the Holos_API planning project), the Holos API
// server from the private holos-run/holos-api: one binary that serves the
// holos.api.v1 services of holos-run/api over ConnectRPC, gRPC and gRPC-Web,
// and MCP at /mcp, at https://holos-api.<ingressDomain>. It is a deployment
// provider of its own, holosAPI (components/providers.cue; interview Q20, Q22), with its own
// namespace, Substrate identity, login audience and Keycloak clients.
//
// It offers a project static sites (staticSites), and answers for the cluster's
// capabilities (capabilities), whose objects it makes for a caller. What a
// project runs is an object of its own in the project's namespace, which
// capabilities-controller serves (Capabilities, components/capabilities.cue).
//
// This file is the provider's shape, which the other components read. The
// component itself, components/holos-api/ with the config/ of
// holos-run/holos-api it vendors, is the garage site's own and private: its directory is the site directory's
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
	// records and the Capability objects. It is the server's --api-namespace,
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

	// principal is the server's ServiceAccount as Substrate's access
	// policies write a member. It is editor of the atespace of each claim in
	// atespaces, and of no other.
	principal: "user:system:serviceaccount:\(namespace):\(server)"

	// spiffeID is the SPIFFE ID of the server's pod certificate from
	// Substrate's pod identity signer, which the substrate component puts on
	// the router's allowed list (ProviderPlatforms), for the request path of
	// the static sites (gate, below).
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
	// gate is the static sites' sign-in gate's, the one confidential client, whose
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
		// gate, the static sites' sign-in gate (HolosAPI.gate), is confidential.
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
	let Sites = [if staticSites.builtIn {"staticsites"}]
	resources: {
		read: list.Concat([["organizations", "projects", "capabilities"], Sites])
		// write are the resources an editor makes and deletes in a project.
		write: Sites
		// admin are the ones only an admin changes: a project's parent, and
		// organizations.
		admin: ["organizations", "projects"]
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
	//   - namespace: the server's own;
	//   - login: the audience every token it accepts carries;
	//   - substrate: its principal, editor of the atespace of each claim in
	//     atespaces, and its pod certificate's SPIFFE ID on the router's
	//     allowed list, where it serves the static sites itself. Nothing else of
	//     holos-api reaches an actor.
	//
	// No gateway: the static sites' zone has a listener and a certificate for
	// each project (staticSites.#Project), not one of the provider's. No
	// appNamespaces: a site runs in its project's namespace, which the claim
	// makes.
	let Namespace = namespace
	let Audience = audience
	let Principal = principal
	let SpiffeID = spiffeID
	platform: {
		namespace: Namespace
		login: audience: Audience
		if staticSites.builtIn {
			substrate: {
				principal: Principal
				identity:  SpiffeID
			}
		}
	}

	// substrate and router are how the server makes the actors of the static
	// sites and reaches them, where they are installed (staticSites):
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

	// shim is what keeps Substrate's shim (components/substrate-shim) off
	// holos-api's actors, whose per-actor names,
	// <actor>.<project>.ate.<domain>, would otherwise reach a static site's
	// page past the gate. Every actor holos-api makes is named site-<site>.
	// Istio matches a host by a prefix or a suffix, never both, so two things
	// keep them off:
	//
	//   - The ALLOW rule of each claim whose atespace holos-api edits
	//     (atespaces, components/project, claim.cue) names these as notHosts
	//     beside the claim's hosts.
	//   - policy, a DENY on the shim's Gateway of every host with these
	//     prefixes, in any atespace: holos-api takes the prefixes in the shim.
	//     No actor of the platform's own atespaces is named so.
	shim: {
		hosts: ["site-*"]
		policy: "\(server)-actors-deny"
	}

	// gate is the static sites' request path, where they are installed
	// (staticSites): the server answers every host of their zone on a second
	// port, asks the person to sign in, and is the only way from outside
	// Substrate to a site's actor.
	//
	//   - port: the gate's own port on the server's pods, and service its
	//     Service, port 80 to port, which each project's route sends to. The
	//     Service has its name from when the port answered other actors too, and
	//     keeps it, since routes in every project's Application send to it.
	//   - client: a confidential Keycloak client of the gate's own, which
	//     holos-controller makes, with the authorization code flow, whose
	//     one redirect URI is the callback on the zone's sign-in host
	//     (staticSites.signin), since Keycloak takes no wildcard in a redirect
	//     URI's host. The server sends PKCE too. ownAudience with full scope off
	//     makes its access tokens' aud the client's ID alone, which the server
	//     checks, so a gate token is no credential for the API, nor an API token
	//     one for the gate. Its access token lives lifespan, after which the
	//     server refreshes it, and so the person's groups. holos-controller
	//     writes the secret once into the Secret secret here; the server reads it
	//     from the mount and answers sign-ins 503 until it is there.
	//   - sessionKeys: a Secret the platform generates once
	//     (#GeneratedSecret), two random keys of 64 letters and digits:
	//     current, which seals and opens the gate's cookies, and previous,
	//     which only opens them, so a rotation by hand that writes the old
	//     current as previous keeps the sessions. They are no secret of
	//     Keycloak's, so the client's secret opens no session.
	//   - idleTimeout: how long a site's actor runs with no request before the
	//     server suspends it; wakeTimeout: how long a request to a sleeping site
	//     is held while it wakes.
	//
	// A person needs a role in the site's project (get on staticsites/api, the
	// API's viewer role and up) or a place in the site's list, and a verified
	// email.
	let Clients = clients
	let Server = server
	gate: {
		enabled:  staticSites.builtIn
		port:     8081
		service:  "\(server)-actors"
		client:   Clients.gate
		lifespan: "5m"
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
	// Static_Sites planning project), where the pin enables holos-api and names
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
	//     to the gate, which the claim's own Application renders
	//     (components/project, claim.cue), as it does the claim's zone. A
	//     project has a DNS level of its own, which the cookies that its pages
	//     share are kept for (pageData).
	//   - signin: the zone's sign-in host, with a listener and a certificate
	//     of its own on the ingress Gateway (components/ingress-gateway), and
	//     the gate's client's one redirect URI. Its label has no dash.
	//   - projects: every claim on the cluster (interview Q6). holos-api edits each one's atespace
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
	//   - installed: whether the cluster has static sites at all. builtIn is
	//     whether holos-api serves them itself, as above, and by is who does:
	//     holos-api, or a program that the site directory brings in its place
	//     (providers.holosAPI.siteServer, clusters.cue; docs/sites.md, A site's
	//     own server of static sites). The zone, each project's part of it and
	//     each claim's atespace are then the same, and name that program.
	//     image, key, pageData and the gate are holos-api's own.
	let HAP = [if enabled {Cluster.pins.holosAPI}, {}][0]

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
			if staticSites.builtIn && staticSites.offered {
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
		builtIn:   HAP.staticSites != _|_
		installed: builtIn || OwnServer
		let OwnServer = [if enabled {Cluster.providers.holosAPI.siteServer != _|_}, false][0]

		// by is who serves the sites: its namespace, its ServiceAccount as
		// Substrate knows it (principal, spiffeID above), the Service of its gate
		// there, which answers every host of the zone on port 80, and the hosts
		// of its actors on the shim, which the shim keeps out (shim, above).
		by: {
			namespace: string
			principal: string
			spiffeID:  string
			service:   string
			hosts: [...string]
		}
		if !OwnServer {
			by: {
				namespace: Namespace
				principal: Principal
				spiffeID:  SpiffeID
				service:   gate.service
				hosts:     shim.hosts
			}
		}
		if OwnServer {
			let Own = Cluster.providers.holosAPI.siteServer
			by: {
				namespace: Own.namespace
				principal: "user:system:serviceaccount:\(Own.namespace):\(Own.serviceAccount)"
				spiffeID:  "spiffe://\(Substrate.trustDomain)/ns/\(Own.namespace)/sa/\(Own.serviceAccount)"
				service:   Own.service
				hosts:     Own.actorHosts
			}
		}
		let By = by

		capability: "static-sites"
		offered:    installed && Cluster.providers.holosAPI.capabilities[capability] != _|_

		pageData: Cluster.providers.holosAPI.sitePageData

		zone: {
			label:  "sites"
			domain: "\(label).\(IngressGateway.domain)"
		}
		signin: {
			label:       "signin" & !~"-"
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
		// which goes to the gate, which answers every host of
		// the zone. holos-api finds the projects to check by the route's label.
		#Project: IngressGateway.#ProjectZone & {
			name: string
			listener: "name": "sites"
			domain:    SitesDomain
			namespace: By.namespace
			service:   By.service
			route: labels: "api.holos.run/static-sites-project": name
		}
		let SitesDomain = zone.domain

		// allowedRoutes admits HTTPRoutes of the server's namespace alone, so
		// no claim takes a site's name.
		allowedRoutes: (IngressGateway.#RoutesOf & {namespace: By.namespace}).out

		registry: {
			repository: "static-site-server"
			if Quay.enabled {
				image: "\(Quay.host)/\(registryOrg)/\(repository)"
			}
		}
		if builtIn {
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

	// atespaces are the claims whose atespace the server of the static sites
	// edits (staticSites.by), by name: every claim, where static sites are
	// installed (staticSites.projects).
	atespaces: staticSites.projects

	labels: {}
}
