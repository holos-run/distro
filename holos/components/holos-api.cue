package holos

import (
	"list"

	providerapps "go.holos.run/distro/holos/providers/apps"
)

// HolosAPI names holos-api, the Holos API server: one binary that serves the
// holos.api.v1 services of holos-run/api over ConnectRPC, gRPC and gRPC-Web,
// and MCP at /mcp, at https://holos-api.<ingressDomain>. It is a deployment
// provider of its own, holosAPI (components/providers.cue; the Holos_API interview,
// Q20, Q22), with its own namespace, login audience and Keycloak clients.
//
// It answers for the cluster's capabilities (capabilities), whose objects it makes
// for a caller. What a project runs is an object of its own in the project's
// namespace. A program of its own serves the static sites (staticSites).
//
// This file is the provider's shape, which the other components read. The
// component, components/holos-api/, calls the package packages.holos.run/api, which
// has the image, the CRDs and the roles, with the values of Packages.api
// (components/packages.cue). It is no part of this module: a fork adds it, or a site
// directory does (docs/packages.md).
//
// The component is behind its cluster's pin, holosAPI (pins/<cluster>.cue):
// a cluster renders it only where the pin sets enabled, and names holos-api in
// its components then (clusters.cue). Until then nothing of it renders, and every
// name it will take stays reserved (AllProviders, components/providers.cue).
HolosAPI: #HolosAPI

#HolosAPI: {
	providerapps.#Provider

	// pinned is whether the cluster pins holos-api at all, and enabled
	// whether its pin turns the component on: the cluster then names
	// holos-api (Takes, clusters.cue).
	pinned:  Cluster.pins.holosAPI != _|_
	enabled: [if pinned {Cluster.pins.holosAPI.enabled && Takes["holos-api"]}, false][0]

	// namespace holds the server, its ServiceAccount, the Organization
	// records and the Capability objects. It and server are constants of the
	// package.
	namespace: "holos-api"
	server:    "holos-api"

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

	// principal is the server's ServiceAccount as Substrate's access
	// policies write a member, and spiffeID the SPIFFE ID that Substrate's pod
	// identity signer gives its pods.
	principal: "user:system:serviceaccount:\(namespace):\(server)"
	spiffeID:  "spiffe://\(Substrate.trustDomain)/ns/\(namespace)/sa/\(server)"

	// group is the API's: every check is a verb on <resource>/api in group, a
	// virtual subresource no object has. roles are the ClusterRoles of the package
	// that grant them, by the project role that holds each: a claim's owners get
	// admin, its editors editor and its viewers viewer, in the claim's
	// namespace (components/project), capped at the claim's ownerAccess.
	// organizations are checked in namespace, where the platform's owners
	// hold admin. capabilities/api lets each member read what the cluster
	// says to their project of a capability. No role grants capabilities
	// itself: the object holds the list of the projects it is limited to.
	group: "api.holos.run"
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
		owner:  Owner
		editor: {admin: "editor", editor: "editor", viewer: "viewer"}[Owner]
		viewer: "viewer"
	}

	// platform is what the platform gives holos-api, as the provider
	// interface names it (#Platform, providers/apps):
	//
	//   - namespace: the server's own;
	//   - login: the audience every token it accepts carries;
	//   - substrate: its principal, and its pod certificate's SPIFFE ID on the
	//     router's allowed list, where static sites are installed.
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
		if staticSites.installed {
			substrate: {
				principal: Principal
				identity:  SpiffeID
			}
		}
	}

	// capabilities are the specs of the Capability objects of the namespace,
	// by name: what the platform's owner offers on the cluster
	// (providers.holosAPI.capabilities, clusters.cue), less one of a package that the
	// site turned off (PackageOff).
	capabilities: {
		if enabled {
			for ID, C in Cluster.providers.holosAPI.capabilities
			let Off = [if PackageOff[ID] != _|_ {PackageOff[ID]}, false][0]
			if !Off {(ID): (#CapabilitySpecOf & {in: C}).out}
		}
	}

	// staticSites is what the platform makes for static sites (the Static_Sites
	// planning project), where the cluster says which program serves them
	// (providers.holosAPI.siteServer, clusters.cue; docs/static-sites.md). A site is
	// at https://<site>.<project>.<zone.domain>, through that program alone:
	//
	//   - installed: whether the cluster has static sites at all, and by who
	//     serves them.
	//   - zone: a zone of its own, sites.<ingressDomain>. Its label is
	//     reserved on every cluster (Projects.reserved), as is the sign-in
	//     host's, whose name under the zone would be a project's.
	//   - signin: the zone's sign-in host, with a listener and a certificate
	//     of its own on the ingress Gateway (components/ingress-gateway). Its
	//     label has no dash.
	//   - projects: every claim on the cluster. The program edits each one's
	//     atespace (atespaces), since it makes the sites' actors there.
	//   - #Project is one project's part of the zone, *.<project>.<zone>, a
	//     listener on the ingress Gateway, a wildcard certificate and a route
	//     to the program, which the claim's own Application renders
	//     (components/project, claim.cue), as it does the claim's zone.
	staticSites: {
		installed: [if enabled {Cluster.providers.holosAPI.siteServer != _|_}, false][0]

		// by is who serves the sites: its namespace, its ServiceAccount as
		// Substrate knows it (principal, spiffeID), the Service there that
		// answers every host of the zone on port 80, and the hosts of its actors
		// on the shim, which the shim keeps out. Substrate's per-actor names,
		// <actor>.<project>.ate.<domain>, would otherwise reach a page past the
		// sign-in, so the ALLOW rule of each claim in atespaces names these as
		// notHosts (components/project, claim.cue).
		by: {
			namespace: string
			principal: string
			spiffeID:  string
			service:   string
			hosts:     [...string]
		}
		// Without a program the names stay those of holos-api, which served the
		// sites itself once: KRO's guards name the one that may edit an atespace
		// on every cluster.
		if !installed {
			by: {
				namespace: Namespace
				principal: Principal
				spiffeID:  SpiffeID
				service:   "holos-api-actors"
				hosts:     ["site-*"]
			}
		}
		if installed {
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

		zone: {
			label:  "sites"
			domain: "\(label).\(IngressGateway.domain)"
		}
		signin: {
			label:       "signin" & !~"-"
			host:        "\(label).\(zone.domain)"
			listener:    IngressGateway.listeners.sites
			certificate: "\(listener)-signin"
		}
		projects: {
			if installed {
				for NAME, _ in clusterProjects[Cluster.name] {(NAME): true}
			}
		}

		// #Project is a project's part of the zone (IngressGateway.#ProjectZone),
		// whose route goes to the program. It finds the projects by the route's
		// label.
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
	}

	// atespaces are the claims whose atespace the server of the static sites
	// edits (staticSites.by), by name: every claim, where static sites are
	// installed (staticSites.projects).
	atespaces: staticSites.projects

	labels: {}
}

// #CapabilitySpecOf is what a cluster says of a capability (in) as the spec of
// its Capability (out): the same, without a list of projects, of lists or of
// forms that is empty.
//
// An apply that writes an empty list leaves it on the object with no owner, so
// no later apply takes it away. The Holos API's definition refuses a list that
// is not read, so once such a capability becomes Open, or on by default, each
// apply is refused. Argo CD then shows the Application as Synced and changes
// nothing (found on marina on 2026-12-23). No list means the same as an empty
// one, since access and enabledByDefault are always written.
#CapabilitySpecOf: {
	in: {...}
	let Lists = ["projects", "enabledProjects", "lists", "forms"]
	out: {
		for K, V in in if !list.Contains(Lists, K) {(K): V}
		for K in Lists if in[K] != _|_ if len(in[K]) > 0 {(K): in[K]}
	}
}
