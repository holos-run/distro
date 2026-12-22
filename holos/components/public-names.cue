package holos

import "net"

// PublicNames are the names Keycloak and the Holos API have in a zone the
// internet can resolve, on a cluster that sets publicNames (#Cluster,
// clusters.cue; docs/public-names.md; the Static_Sites planning project).
//
// The private CA signs nothing outside the cluster's private zone
// (PrivateCA.permittedDNSDomains), so these names have a certificate from
// Let's Encrypt, and the trust bundle every in-cluster client mounts holds
// Let's Encrypt's roots beside the private one (components/private-ca-bundle).
PublicNames: {
	let C = Cluster.publicNames

	enabled: C != _|_
	// issuer is whether Keycloak's URL and the Holos API's are the public
	// ones, and open whether the second Gateway renders.
	issuer: [if enabled {C.issuer}, false][0]
	open: [if enabled {C.open}, false][0]

	// upload is whether the uploads of static sites have a name of their own,
	// and proxyProtocol whether the second Gateway takes the client's address
	// from what forwards to it.
	upload: [if enabled {C.upload != _|_}, false][0]
	proxyProtocol: [if enabled {C.proxyProtocol}, false][0]

	// services are the platform hosts that have a public name.
	services: ["keycloak", "holos-api"]

	if enabled {
		domain:   C.domain
		zone:     C.zone
		wildcard: "*.\(domain)"
		hosts: {
			for S in services {(S): "\(S).\(domain)"}
			if upload {"upload": "upload.\(domain)"}
		}
	}

	// listener is the ingress Gateway's for *.<domain>, which admits what the
	// https listener does.
	listener: "public"
	parentRef: {
		for K, V in IngressGateway.parentRef if K != "sectionName" {(K): V}
		sectionName: listener
	}

	// certificate is *.<domain>'s, in the Gateways' namespace, from acme, an
	// Issuer of that namespace alone, so nothing else in the cluster can ask
	// it for a name. The platform secret token is written in the Secrets
	// Manager by a platform owner: a Cloudflare API token that may edit zone,
	// under tokenKey.
	certificate: "public-wildcard"
	secret:      "\(certificate)-tls"
	acme: {
		issuer:   "letsencrypt"
		server:   "https://acme-v02.api.letsencrypt.org/directory"
		token:    "cloudflare-api-token"
		tokenKey: "api-token"
	}

	// gateway is the second Gateway, with an address, a pool and a mesh
	// identity of its own. No workload that admits the ingress Gateway by its
	// principal admits this one.
	gateway: {
		name:           "public"
		serviceAccount: "public-gateway"
		parameters:     "public-gateway"
		if Cluster.ingress.loadBalancer != _|_ {
			address: net.AddIP(Cluster.ingress.loadBalancer.gateway, 1)
			// The address is in the cluster's block (clusters.cue), or the
			// render fails.
			if open {
				_inBlock: true & Cluster.ingress.loadBalancer._n.gateway < Cluster.ingress.loadBalancer._n.stop
			}
		}

		// #ParentRef attaches a route to the listener of one host.
		#ParentRef: {
			group:       "gateway.networking.k8s.io"
			kind:        "Gateway"
			namespace:   IngressGateway.namespace
			"name":      gateway.name
			sectionName: "keycloak" | "holos-api" | "upload"
		}

		// log is the provider of the Gateway's request log, one JSON object a
		// line on the proxy's standard output (components/istiod). It has no
		// path, since the path of an upload holds the secret that lets it in.
		// requestID is in the Holos API's log line of an upload too.
		log: {
			name: "public-gateway-log"
			fields: {
				time:      "%START_TIME%"
				source:    "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"
				host:      "%REQ(:AUTHORITY)%"
				method:    "%REQ(:METHOD)%"
				status:    "%RESPONSE_CODE%"
				reason:    "%RESPONSE_CODE_DETAILS%"
				received:  "%BYTES_RECEIVED%"
				sent:      "%BYTES_SENT%"
				duration:  "%DURATION%"
				userAgent: "%REQ(USER-AGENT)%"
				requestID: "%REQ(X-REQUEST-ID)%"
			}
		}

		// sources are the only address blocks that may use the upload name
		// here, any when empty.
		sources: [if upload {C.upload.sources}, []][0]
	}

	// paths are what the second Gateway serves of each host, matched exactly.
	// Keycloak's are the two forms of the issuer's metadata and the token
	// endpoint: a person's browser opens the sign-in page on the private
	// network. The Holos API's are the MCP endpoint and its metadata. The
	// upload name's one path, on both Gateways, is uploadMatch.
	paths: {
		keycloak: [
			"/.well-known/oauth-authorization-server/realms/\(Keycloak.realm)",
			"/realms/\(Keycloak.realm)/.well-known/openid-configuration",
			"/realms/\(Keycloak.realm)/protocol/openid-connect/token",
		]
		"holos-api": [
			"/mcp",
			"/.well-known/oauth-protected-resource/mcp",
		]
	}
	// uploadMatch is where the Holos API takes uploads: under /upload/, by POST.
	uploadMatch: {
		method: "POST"
		path: {type: "PathPrefix", value: "/upload/"}
	}
	// #Matches are the matches of a host's paths in an HTTPRoute rule.
	#Matches: {
		service: "keycloak" | "holos-api"
		out: [for P in paths[service] {path: {type: "Exact", value: P}}]
	}
}
