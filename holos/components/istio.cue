package holos

import (
	"strconv"
	"strings"
)

// Istio's release on this cluster, from its pins (pins/<cluster>.cue). The
// names are in istio.cue at the platform root.
Istio: {
	let Pins = Cluster.pins.istio

	// version is the release of all four charts, from
	// oci://ghcr.io/istio/release/charts, and of the images. It is of the
	// minor the gateway-api component's CRDs match, or the next. 1.31 lists
	// Kubernetes 1.32 to 1.36, and 1.32 lists 1.33 to 1.37.
	version: Pins.version

	// images are the ambient profile's distroless images on docker.io/istio,
	// pinned by digest (the tag is kept for the reader). proxyv2 runs every
	// gateway and waypoint istiod deploys, so it is pinned in istiod's values,
	// from which istiod renders their Deployments.
	images: {for NAME, DIGEST in Pins.digests {(NAME): "docker.io/istio/\(NAME):\(version)-distroless@\(DIGEST)"}}

	// reconcilesEnrollment is whether istio-cni can re-enrol a pod whose
	// network namespace was replaced, as when a pod outlives its node's
	// reboot (istio/istio#61183). 1.31.5 is the first 1.31 release with it,
	// and 1.32.1 the first 1.32; 1.32.0 lacks it.
	let V = [for N in strings.Split(version, ".") {strconv.Atoi(N)}]
	reconcilesEnrollment: V[0] > 1 || V[1] > 32 ||
		(V[1] == 32 && V[2] >= 1) || (V[1] == 31 && V[2] >= 5)
}

// RequestLog is the log of requests of the platform's gateways and of the
// waypoints, one JSON object a line on the proxy's standard output, and what a
// refusal's answer says, so that a refused request can be found in the log.
RequestLog: {
	// name is the provider's in the mesh configuration (components/istiod). It
	// logs nothing until a Telemetry names it.
	name: "request-log"

	// fields are the line's. caller is the mesh identity of who called, which a
	// waypoint sees and a gateway, whose callers are outside the mesh, does not.
	// reason names the policy that refused. A refusal that no ALLOW matched has
	// matched_policy[none]. The project whose name was called is not here, since
	// Envoy cannot take it out of the host: the collector does
	// (components/opentelemetry-collector).
	//
	// path has no query, and is empty where it holds the secret of an upload
	// (PublicNames.uploadMatch): for the upload name, and under /upload/ on any
	// other.
	fields: {
		time:      "%START_TIME%"
		requestID: "%REQ(X-REQUEST-ID)%"
		source:    "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"
		caller:    "%FILTER_STATE(io.istio.peer_principal:PLAIN)%"
		host:      "%REQ(:AUTHORITY)%"
		method:    "%REQ(:METHOD)%"
		path:      "%CEL(request.host.matches('(?i)^upload[.]') || request.url_path.matches('(?i)^/+upload(/|$)') ? '' : request.url_path)%"
		status:    "%RESPONSE_CODE%"
		reason:    "%RESPONSE_CODE_DETAILS%"
		received:  "%BYTES_RECEIVED%"
		sent:      "%BYTES_SENT%"
		duration:  "%DURATION%"
		userAgent: "%REQ(USER-AGENT)%"
	}

	// direct is the provider of a waypoint's log for a caller that is not the ingress
	// Gateway. The line is the same but for source, which is then the address that
	// called, and not one that the caller wrote into X-Forwarded-For. Only the
	// Gateway writes there what it saw.
	direct: "\(name)-direct"
	directFields: {
		for K, V in fields if K != "source" {(K): V}
		source: "%FILTER_STATE(envoy.filters.listener.original_dst.remote_ip:FIELD:ip)%"
	}

	// #Logging is a Telemetry's accessLogging. With refusals, it logs a request
	// that a policy refused and no other: an AuthorizationPolicy's, a
	// RequestAuthentication's or an external authorization server's. What the
	// app itself answers is not one.
	#Logging: {
		refusals: bool
		out: [{
			providers: [{"name": name}]
			if refusals {
				filter: expression: Refused
			}
		}]
	}
	let Refused = strings.Join([for R in ["rbac_access_denied", "jwt_authn", "ext_authz"] {"response.code_details.startsWith('\(R)')"}], " || ")

	// #WaypointLogging is the accessLogging of a waypoint's Telemetry: its refusals,
	// each once. gateway is the mesh identity of the ingress Gateway, the one caller
	// whose word for the client's address counts.
	#WaypointLogging: {
		gateway: string
		let Peer = "filter_state['io.istio.peer_principal']"
		let ByGateway = "'io.istio.peer_principal' in filter_state && \(Peer) == b'spiffe://\(gateway)'"
		out: [
			{providers: [{"name": name}], filter: expression: "(\(Refused)) && \(ByGateway)"},
			{providers: [{"name": direct}], filter: expression: "(\(Refused)) && !(\(ByGateway))"},
		]
	}

	// #Answer is the spec of the EnvoyFilter that puts the request's ID in every
	// answer, as X-Request-Id, and in what a person or a program reads when the
	// proxy itself refuses. An app's own 403 stays as it is. Istio has no field
	// for either. An EnvoyFilter names what is inside Envoy's configuration, so
	// it is checked at each Istio upgrade (README.md, "Istio").
	//
	// % starts a variable in the text, so a literal one is %%.
	#Answer: {
		target: {group: "gateway.networking.k8s.io", kind: "Gateway" | "GatewayClass", name: string}
		let ID = "%REQ(X-REQUEST-ID)%"
		let Refused = {status_code_filter: comparison: {op: "EQ", value: {default_value: 403, runtime_key: "holos_refused_status"}}}
		out: {
			targetRefs: [target]
			configPatches: [{
				applyTo: "NETWORK_FILTER"
				match: listener: filterChain: filter: name: "envoy.filters.network.http_connection_manager"
				patch: {
					operation: "MERGE"
					value: typed_config: {
						"@type":                           "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager"
						always_set_request_id_in_response: true
						local_reply_config: mappers: [{
							filter: and_filter: filters: [Refused, {
								header_filter: header: {name: "accept", string_match: contains: "text/html"}
							}]
							body_format_override: {
								content_type: "text/html; charset=UTF-8"
								text_format_source: inline_string: """
									<!doctype html>
									<html lang="en">
									<head>
									<meta charset="utf-8">
									<meta name="viewport" content="width=device-width, initial-scale=1">
									<title>Access refused</title>
									<style>
									:root { color-scheme: light dark; }
									body { font: 1rem/1.5 system-ui, sans-serif; max-width: 36rem; margin: 4rem auto; padding: 0 1rem; }
									code { font-size: 1.1em; overflow-wrap: anywhere; }
									</style>
									</head>
									<body>
									<h1>Access refused</h1>
									<p>A rule of the platform refused this request before it reached the app.</p>
									<p>If you need access, give this request ID to the owner of the app:</p>
									<p><code>\(ID)</code></p>
									</body>
									</html>

									"""
							}
						}, {
							filter: Refused
							body_format_override: text_format_source: inline_string: "%LOCAL_REPLY_BODY%\nrequest ID: \(ID)\n"
						}]
					}
				}
			}]
		}
	}
}
