package holos

// Temporal is the Temporal server on a cluster that names temporal (the
// Temporal planning project): temporalio's temporal chart, its own
// CloudNativePG cluster in its own namespace, and Keycloak as the issuer of
// every token it accepts. The temporal component renders it, with its web UI,
// its two Keycloak clients and its two routes; the later parts, a claim's
// Temporal namespace and the worker controller, read its names here.
//
// Temporal's default Authorizer and ClaimMapper check a token's signature
// against the realm's JWKS and its aud against authorization.audience, and
// read the permissions claim, a list of <namespace>:<role> entries. The
// realm puts each user's groups' temporal-permissions attribute in that claim
// (a later Client's userAttributeClaims); a GroupAttribute adds one value to
// a group's attribute, as the component does for the platform's owners.
// Both clients put the attribute in that claim, and temporal in aud, of the
// access token alone: an ID token, such as kubectl's, names its own client in
// aud and is refused.
//
// To bump a cluster, set its pins.temporal to the chart's version, its
// appVersion, the UI's release that the chart's web.image.tag names, the
// three images' index digests at their tags and the database's tag, re-read the chart's values.yaml and templates against the component's
// values and patches, and re-render: holos pulls the chart by version into
// the component's vendor/ cache, which is committed. The schema Job's name
// follows the chart's version and the schema settings, so it runs again.
Temporal: {
	// version is the server's release, the chart's appVersion, which is the
	// admin tools' tag too.
	version?: string

	chart: {
		name:     "temporal"
		version?: string
		release:  Temporal.release
		repository: {
			name: "temporal"
			url:  "https://go.temporal.io/helm-charts"
		}
	}

	// images are the upstream server, admin tools and web UI, by index
	// digest. None is rebuilt: what Temporal needs of the platform, the
	// private root, each pod mounts.
	images: {
		server: {
			repository: "docker.io/temporalio/server"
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
	namespace: "temporal"
	release:   "temporal"

	// services are the server's services, each a Deployment of its own. The
	// internal frontend serves the server's own worker service and the
	// platform's admin calls, with no Authorizer (internalFrontend).
	services: ["frontend", "internal-frontend", "history", "matching", "worker"]

	// serviceAccounts are the ServiceAccounts of the server's services, of
	// the web UI, of the admin tools, of the schema Job and of the namespace
	// Job a later part adds, each the mesh identity its pods carry. The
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
	// public name, temporal-grpc.<ingressDomain>, where a GRPCRoute on the
	// ingress gateway's HTTPS listener sends gRPC to port: the address the
	// temporal CLI and a worker outside the cluster dial on 443, with TLS
	// and a token.
	frontend: {
		service:  "\(release)-frontend"
		port:     7233
		httpPort: 7243
		address:  "\(service).\(namespace).svc:\(port)"
		if Takes.temporal {
			host: IngressGateway.hosts["temporal-grpc"]
		}
	}

	// web is the web UI, temporalio/ui's server, at temporal.<ingressDomain>
	// behind the gateway, on its plain HTTP port. It signs a person in
	// through the confidential client clients.web, does the code exchange
	// itself, and sends the person's access token to the frontend with every
	// call. callback is the path its OIDC callback serves (ui-server's
	// server/route/auth.go), and secret the Secret in this namespace the
	// platform controller delivers the client's secret to.
	web: {
		service: "\(release)-web"
		port:    8080
		if Takes.temporal {
			host:     IngressGateway.hosts.temporal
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
		cli: "temporal"
		web: "temporal-ui"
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
	database: {
		cluster:     "\(release)-db"
		host:        "\(cluster)-rw"
		port:        5432
		owner:       "temporal"
		default:     "temporal"
		visibility:  "temporal_visibility"
		secret:      cluster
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
		audience:         "temporal"
		permissionsClaim: "permissions"
		attribute:        "temporal-permissions"
		systemNamespace:  "temporal-system"
	}

	// owners is the permission the platform's owners hold, Temporal's system
	// read role, on Keycloak.groups.owners.
	owners: permission: "\(authorization.systemNamespace):read"

	// The versions, from the cluster's pin, which only a cluster that names
	// temporal sets (clusters.cue): elsewhere they are left open, and the
	// component renders nothing.
	let P = Cluster.pins.temporal
	if P != _|_ {
		version: P.version
		chart: version: P.chart
		images: {
			server: tag:     "\(version)@\(P.digests.server)"
			adminTools: tag: "\(version)@\(P.digests.adminTools)"
			ui: tag:         "\(P.ui)@\(P.digests.ui)"
		}
		database: postgresql: "ghcr.io/cloudnative-pg/postgresql:\(P.postgresql)"
	}
}
