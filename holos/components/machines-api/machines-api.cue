package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// machines-api is the server that answers a stock fly CLI on the cluster
// (the Machines_Service_On_Marina planning project), at
// https://machines-api.<ingressDomain>: one Deployment of the release's
// distroless image, serving plain HTTP on 8080 behind the ingress gateway,
// which terminates TLS, in the mesh namespace machines-api. It is deployed the
// way the Secrets Manager is (components/secrets-manager).
//
// Every call carries one token, a Kubernetes ServiceAccount token of the
// app's ServiceAccount with the server's own audience, which
// `kubectl machines token` mints: the bearer on the API planes and the
// password of registry user x. The server verifies it against the cluster's
// issuer, accepts it only for MachinesAPI.appServiceAccount, and lets it act
// on the app its namespace names and no other (interview Q23, Q25, Q26). It
// acts under its own ServiceAccount and impersonates no one. It holds no
// grant of its own: a claim that opts in grants it what it needs in the
// claim's namespace and atespace (#Project.machinesAPI, components/project).
//
// MachinesAPI (components/machines-api.cue) holds the release, the names, the
// host, the issuer and the audience.
//
// The server keeps each app's state as Release and Machine objects, group
// machines.holos.run, in the app's namespace (the project's section 5). Their
// CRDs are the release asset machines-api-crds-v<version>.yaml, vendored
// unmodified in vendor/<version>/ for each version a cluster pins. They are
// validated by CEL in the API server, with no webhook, so ADR 0003 has
// nothing to check. v0.11.0's, with the sha256 the release's
// kubectl-machines_v0.11.0_checksums.txt lists for it:
// https://github.com/holos-run/machines-api/releases/download/v0.11.0/machines-api-crds-v0.11.0.yaml
// sha256:619c4cd151d1e6d9c0d5029573f839c41251b4fdadeffb207604c829836d12b8
//
// They render in this component, beside the server, and Argo CD applies a
// CustomResourceDefinition before the other kinds of the same sync, as it
// does holos-controller's. The server needs them only when a call reads or
// writes an app's state. No ClusterRole aggregates these kinds to admin:
// only the server writes them, under the Role an opted-in claim grants it,
// and the claim's AppProject refuses them, since they are not on its list
// (#ProjectKinds, manifests.cue).

let MA = MachinesAPI
let NS = MA.namespace
let Name = MA.name
let Labels = {"app.kubernetes.io/name": Name}

// SATokenDir is the pod's own ServiceAccount mount, whose ca.crt is the
// cluster's CA, which signed the API server's certificate, and whose token is
// the bearer of the server's calls to the issuer's host for discovery and the
// JWKS, as for Substrate's API server (Authentication, components/substrate).
// The server sends it to no other host. The kubelet rotates the token in
// place, and the server reads the file for each call.
let SATokenDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// Vendor is the pinned release's vendored files.
let Vendor = "vendor/\(MA.version)"

holos: spec: artifacts: [(#FileArtifact & {
	files: ["\(Vendor)/machines-api-crds-v\(MA.version).yaml"]

	// Argo CD does not prune the CRDs: deleting one deletes every object of
	// its kind, and the Releases are the record of each deploy.
	patches: list.Concat([[{
		target: {
			group: "apiextensions.k8s.io"
			kind:  "CustomResourceDefinition"
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: "any"
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
		})
	}], OnRequestPath.patches])

	resources: {
		// Its routes, the API's and every app's, are on the ingress
		// Gateway's shared listener, which admits the platform's
		// namespaces alone (IngressGateway.routes): without the label no
		// app's name would answer.
		Namespace: (NS): metadata: labels: Istio.ambient & Substrate.api.access & IngressGateway.routes

		// The server's own identity: its mesh identity, and the account
		// every Kubernetes call it makes is audited under. Fetching the
		// issuer's discovery document and JWKS needs no grant of its own:
		// the API server's default ClusterRoleBinding
		// system:service-account-issuer-discovery admits every
		// ServiceAccount.
		ServiceAccount: (Name): metadata: namespace: NS

		// The guard rails (MachinesAPI.rules), as the JSON the server reads
		// from MachinesAPI.rulesFile at startup. A release before the one
		// that reads it ignores the file and its variable.
		ConfigMap: (MA.rulesConfigMap): {
			metadata: namespace: NS
			data: (MA.rulesKey): RulesJSON
		}

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica, replaced rather than rolled: later releases
				// keep each Machine's lease in memory (the project's
				// section 5), and two replicas would each hold their own.
				replicas: 1
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					// The rules are read once at startup, so a change to them
					// replaces the pod.
					metadata: {
						labels: Labels
						annotations: "holos.run/rules-hash": strings.SliceRunes(hex.Encode(sha256.Sum256(RulesJSON)), 0, 8)
					}
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: true
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: MA.image
							env:   Env
							ports: list.Concat([[{name: "http", containerPort: MA.port}], OnSecrets.containerPorts, OnAppRoles.containerPorts])
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							volumeMounts: list.Concat([RulesMounts, OnSubstrate.mounts, OnRequestPath.mounts])
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						volumes: list.Concat([RulesVolumes, OnSubstrate.volumes])
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: list.Concat([[{name: "http", port: MA.port, targetPort: "http"}], OnSecrets.servicePorts])
			}
		}

		// Every path goes to the server: the Machines API under /v1, uiex
		// under /api/v1, GraphQL at /graphql, the registry under /v2, and
		// /healthz, which tells only the version.
		//
		// flyctl's HTTP client repeats a POST on a 502 or a 503, so the server
		// never answers either after a side effect, and nothing between it and
		// flyctl may repeat a request it has received. The standard channel's
		// HTTPRoute has no retry field (gateway-api), so istiod gives this
		// route its default policy: two retries on connect-failure,
		// refused-stream, and the gRPC statuses unavailable and cancelled,
		// and on no HTTP status, since it names no retriable code. Each is a
		// request that never reached the server or an answer the server does
		// not give, so no request is repeated once the server has it.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [MA.host]
				rules: [{backendRefs: [{name: Name, port: MA.port}]}]
			}
		}

		// The grant to read the worker pods' logs (MachinesAPI.workerLogs),
		// in the pool's namespace and no other: list on pods, to find the
		// worker pods, and get on pods/log, to follow each one's log; with
		// byPool list on workerpools.ate.dev, to find the pools the
		// Machines' worker selector matches, and without it get on pods, the
		// restart count an older release reads. It lists rather than
		// watches, so it holds no watch. A pod's log there holds the output
		// of every actor on it, whichever claim's, and the grant reaches
		// every pod there, whatever pool the server follows, so the server
		// keeps only its Machines' lines
		// (security-the-service-reads-every-tenants-worker-logs).
		if MA.workerLogs.grant {
			Role: (MA.workerLogs.role): {
				metadata: namespace: MA.workerLogs.namespace
				rules: MA.workerLogs.rules
			}
			RoleBinding: (MA.workerLogs.role): {
				metadata: namespace: MA.workerLogs.namespace
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     MA.workerLogs.role
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The server's get on the claims' robot Secrets in its own namespace,
		// by name, and no other Secret (MachinesAPI.registryFront). Only with
		// an opted-in claim: a rule with no resourceNames would reach every
		// Secret here. holos-controller writes each Secret, under the grant the
		// claim renders (components/project); the server only reads it.
		if MA.registryFront.enabled && len(MA.apps) > 0 {
			Role: (MA.registryFront.rbac): {
				metadata: namespace: NS
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: [for APP in MA.apps {"\(MA.registryFront.secretPrefix)\(APP)"}]
					verbs: ["get"]
				}]
			}
			RoleBinding: (MA.registryFront.rbac): {
				metadata: namespace: NS
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     MA.registryFront.rbac
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The secrets listener answers the egress gateway alone
		// (MachinesAPI.secrets): ztunnel refuses port 8081 to every
		// connection whose mesh identity is not the gateway's, a plaintext
		// one with none among them, as Istio's STRICT mode itself is
		// rendered for ztunnel. A deny, so the API's port keeps admitting
		// the ingress gateway and the kubelet's probes as before.
		if MA.secrets.enabled {
			AuthorizationPolicy: "\(Name)-secrets": {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: Labels
					action: "DENY"
					rules: [{
						from: [{source: notPrincipals: [MA.secrets.egressPrincipal]}]
						to: [{operation: ports: ["\(MA.secrets.port)"]}]
					}]
				}
			}
		}

		// Each app's own name, <app>.<ingressDomain>, on the request path
		// (MachinesAPI.requestPath): every host of the HTTPS listener's
		// wildcard that no platform service's route names. Gateway API
		// prefers a route's exact hostname to a wildcard, so the platform's
		// names, machines-api's own among them, keep their routes, and a
		// claim's zone and the ate and k8s listeners are listeners of their
		// own with more specific hostnames. The wildcard also matches names
		// of more than one label, which the server refuses with a 404, and
		// a platform label with no route on this cluster, which no claim
		// can take (Projects.reserved), so the server finds no app for it.
		// The server checks the app's token itself; the same retry policy
		// holds as for the route above.
		//
		// With appRoles each opted-in claim's app has a route of its own to
		// its sign-in proxy instead (AppRoles, below), and the wildcard is
		// not rendered: a name no claim holds finds no route.
		if MA.requestPath && !MA.appRoles.enabled {
			HTTPRoute: "\(Name)-apps": {
				metadata: namespace: NS
				spec: {
					parentRefs: [IngressGateway.parentRef]
					hostnames: [IngressGateway.wildcard]
					rules: [{backendRefs: [{name: Name, port: MA.port}]}]
				}
			}
		}

		if MA.appRoles.enabled {
			AppRoles
		}
	}
}).artifact]

let AR = MA.appRoles

// IdentityHeaders are the request headers an auth proxy names a person with,
// which each app's route removes from every request before the sign-in
// proxy, as the board's route does (components/product-planboard). The four
// the proxy sets for the app (AppHeaders) are also removed spelled with
// underscores for their dashes, which a proxy may read as the same header.
// A filter takes at most 16 names, so the rest, and spellings that mix
// dashes and underscores, are left to the server, which takes off every
// spelling of these with an underscore, and the token headers, again.
let AppHeaders = [
	"X-Forwarded-User",
	"X-Forwarded-Email",
	"X-Forwarded-Groups",
	"X-Forwarded-Preferred-Username",
]
let IdentityHeaders = list.Concat([AppHeaders, [
	"X-Auth-Request-User",
	"X-Auth-Request-Email",
	"X-Auth-Request-Groups",
	"X-Auth-Request-Preferred-Username",
	"X-Auth-Request-Access-Token",
	"X-Forwarded-Access-Token",
], [for H in AppHeaders {strings.Replace(H, "-", "_", -1)}]])

// CAMount is where the private-ca ConfigMap is mounted in the sign-in
// proxies, which reach Keycloak at its public name through the ingress
// gateway.
let CAMount = "/etc/private-ca"

// #ProxyArgs are a sign-in proxy's arguments for one claim C, every one
// stated, with no configuration file, as the board's are
// (components/product-planboard):
//
//   - The claim's own client, public, with PKCE, so there is no client
//     secret; a secret file of /dev/null gets past oauth2-proxy's check for
//     one. The scopes are the realm's defaults, groups among them. The
//     callback is the app's own.
//   - The upstream is the app plane's Service, dialed by its name so
//     ztunnel sends it through the waypoint, with the Host kept, which the
//     server reads the app from. It sends the session's ID token as the
//     bearer, which the waypoint checks and removes, and the person's
//     identity in the X-Forwarded user, email, preferred username and
//     groups headers, which the app receives (pass-user-headers); never the
//     access token.
//   - skip-jwt-bearer-tokens with kubectl's audience: a request that brings
//     a realm ID token for kubectl, or for this claim's client, as a bearer
//     passes without a session, so curl reaches an app with the token a
//     person signs in to kubectl with. A token for another app's client is
//     refused here, and again by the waypoint.
//   - Any realm user may sign in: the waypoint decides. cookie-refresh
//     renews the five-minute ID token once the session is a minute old. The
//     provider button is skipped, so a request with no session goes
//     straight to Keycloak. Not reverse-proxy, so a client's
//     X-Forwarded-Host is not read.
#ProxyArgs: {
	C: _
	out: [
		"--http-address=0.0.0.0:\(AR.proxyPort)",
		"--provider=oidc",
		"--oidc-issuer-url=\(Keycloak.issuer)",
		"--client-id=\(C.client)",
		"--client-secret-file=/dev/null",
		"--code-challenge-method=S256",
		"--scope=openid profile email groups",
		"--redirect-url=\(C.callback)",
		"--upstream=\(AR.upstream)",
		"--pass-host-header=true",
		"--pass-authorization-header=true",
		"--set-authorization-header=false",
		"--pass-access-token=false",
		"--pass-user-headers=true",
		"--pass-basic-auth=false",
		"--skip-jwt-bearer-tokens=true",
		"--extra-jwt-issuers=\(Keycloak.issuer)=\(Keycloak.clients.kubectl)",
		"--cookie-refresh=1m",
		"--cookie-secure=true",
		"--cookie-samesite=lax",
		"--email-domain=*",
		"--skip-provider-button=true",
	]
}

// RoleRules are the waypoint's rules, two for each opted-in claim
// (MachinesAPI.appRoles.claims): its app's host, from its own sign-in
// proxy's mesh identity, with a token the RequestAuthentication verified
// from the realm for the claim's own client or kubectl, the reads for the
// claim's three groups and every other method for its owner and editor
// groups. The requestPrincipals condition is what refuses a request with no
// token, which RequestAuthentication passes as anonymous.
let RoleRules = [for APP, C in AR.claims for R in [
	{
		to: [{operation: {hosts: C.hosts, methods: AR.reads}}]
		groups: [C.owner, C.editor, C.viewer]
	},
	{
		to: [{operation: {hosts: C.hosts, notMethods: AR.reads}}]
		groups: [C.owner, C.editor]
	},
] {
	from: [{source: {
		principals: [C.proxy.principal]
		requestPrincipals: ["\(Keycloak.issuer)/*"]
	}}]
	to: R.to
	when: [
		{key: "request.auth.audiences", values: C.audiences},
		{key: "request.auth.claims[\(Keycloak.groupsClaim)]", values: list.SortStrings(R.groups)},
	]
}]

// StatusGE400 is a filter of Envoy's on a response's status, 400 and above.
let StatusGE400 = {status_code_filter: comparison: {
	op: "GE"
	value: {default_value: 400, runtime_key: "machines_api.status_ge_400"}
}}

// LocalReply is the waypoint's answer to a request it refuses: Envoy's own
// body, RBAC: access denied for a policy's refusal, with the request ID the
// waypoint holds for the request after it, and that ID in the x-request-id
// response header, so a person can quote it and an operator can find the
// waypoint's access log line (AccessLog). Istio's stock body has no ID. It
// applies to every local reply of 400 and above, the 401 of a bad token
// among them, and to no answer from the server or an app.
let LocalReply = {
	let Format = "%LOCAL_REPLY_BODY%. Request ID: %REQ(X-REQUEST-ID)%\n"
	mappers: [{
		filter: StatusGE400
		headers_to_add: [{
			header: {key: "x-request-id", value: "%REQ(X-REQUEST-ID)%"}
			append_action: "OVERWRITE_IF_EXISTS_OR_ADD"
		}]
		body_format_override: {
			text_format_source: inline_string: Format
			content_type: "text/plain; charset=utf-8"
		}
	}]
}

// AccessLog is the waypoint's access log, on its stdout, for every answer of
// 400 and above, so the request ID a refusal names finds its line:
// kubectl logs -n machines-api deploy/machines-api-waypoint | grep <id>.
// The mesh logs nothing otherwise. A format of its own rather than a
// Telemetry's, whose format would be Istio's default and carry the path with
// its query: the time, the request ID, the host, the method, the status and
// why, and the Istio policy that refused it, and no path, header or cookie.
let AccessLog = [{
	name:   "envoy.access_loggers.stdout"
	filter: StatusGE400
	typed_config: {
		"@type": "type.googleapis.com/envoy.extensions.access_loggers.stream.v3.StdoutAccessLog"
		log_format: text_format_source: inline_string: "[%START_TIME%] request_id=%REQ(X-REQUEST-ID)% host=%REQ(:AUTHORITY)% method=%REQ(:METHOD)% status=%RESPONSE_CODE% details=%RESPONSE_CODE_DETAILS%\n"
	}
}]

// AppRoles is the sign-in and the role check in front of the app plane
// (MachinesAPI.appRoles). A request for an app's name takes this path:
//
//	browser or curl
//	  -> the ingress gateway, the app's own route signin-<app>, which
//	     removes the identity headers
//	  -> the app's sign-in proxy, which sends a request with no session to
//	     Keycloak with the app's own client, and otherwise adds the ID token
//	     as a bearer and the identity headers, to the app plane's Service,
//	     keeping the Host
//	  -> ztunnel, to the waypoint over HBONE
//	  -> the waypoint: RequestAuthentication (the realm), AuthorizationPolicy
//	     (the app's proxy, the app's client or kubectl, the claim's groups by
//	     host and method), or 403 RBAC: access denied with the request ID
//	  -> the server's app plane, which takes off the token and the session
//	     cookies, and on to a Machine through Substrate's router
let AppRoles = {
	// The app plane, with the waypoint. Port http, so the waypoint reads it
	// as HTTP.
	Service: (AR.service): {
		metadata: {
			namespace: NS
			labels: "istio.io/use-waypoint": AR.waypoint.name
		}
		spec: {
			selector: Labels
			ports: [{name: "http", port: AR.port, targetPort: "apps"}]
		}
	}

	// The waypoint, for the Services that name it, of which there is one.
	// One HBONE listener, which is how ztunnel hands it a connection.
	Gateway: (AR.waypoint.name): {
		metadata: {
			namespace: NS
			labels: "istio.io/waypoint-for": "service"
		}
		spec: {
			gatewayClassName: AR.waypoint.class
			listeners: [{name: "mesh", port: 15008, protocol: "HBONE"}]
		}
	}

	// A bearer token, when the request has one, must be a realm ID token for
	// an app's client or for kubectl; any other is a 401. The policy then
	// takes only the host's own app's client or kubectl. A request with none
	// passes here as anonymous, and RoleRules refuse it. The token is not
	// forwarded: the waypoint removes it, and the server would.
	RequestAuthentication: (AR.waypoint.name): {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			jwtRules: [{
				issuer:    Keycloak.issuer
				audiences: AR.audiences
				fromHeaders: [{name: "Authorization", prefix: "Bearer "}]
				forwardOriginalToken: false
			}]
		}
	}

	// Who reaches which app's name (RoleRules). An ALLOW policy refuses every
	// request no rule matches, so with no opted-in claim it refuses all.
	AuthorizationPolicy: (AR.waypoint.name): {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			action: "ALLOW"
			rules:  RoleRules
		}
	}

	// The refusal with its request ID (LocalReply) and the access log
	// (AccessLog), merged into the waypoint's HTTP connection managers.
	EnvoyFilter: "\(AR.waypoint.name)-local-reply": {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			configPatches: [{
				applyTo: "NETWORK_FILTER"
				match: listener: filterChain: filter: name: "envoy.filters.network.http_connection_manager"
				patch: {
					operation: "MERGE"
					value: typed_config: {
						"@type":            "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager"
						local_reply_config: LocalReply
						access_log:         AccessLog
					}
				}
			}]
		}
	}

	// ztunnel admits the app plane's port from the waypoint alone, a
	// plaintext caller with no identity among those refused, so a pod that
	// dials the server's address past the waypoint is refused. A deny, as
	// for the secrets port, so the API's port is as before.
	AuthorizationPolicy: "\(Name)-apps": {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: Labels
			action: "DENY"
			rules: [{
				from: [{source: notPrincipals: [AR.waypoint.principal]}]
				to: [{operation: ports: ["\(AR.port)"]}]
			}]
		}
	}

	// ztunnel admits every sign-in proxy's port from the ingress gateway's
	// mesh identity alone.
	AuthorizationPolicy: "signin": {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: AR.proxyPods
			action: "ALLOW"
			rules: [{
				from: [{source: principals: [IngressGateway.principal]}]
				to: [{operation: ports: ["\(AR.proxyPort)"]}]
			}]
		}
	}

	// Each client names the Instance in keycloak, which holos-controller
	// allows only with a ReferenceGrant there.
	ReferenceGrant: "\(Name)-clients": {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: namespace: PlatformController.instance.namespace
		spec: {
			from: [{
				group:     "keycloak.holos.run"
				kind:      "Client"
				namespace: NS
			}]
			to: [{
				group: "keycloak.holos.run"
				kind:  "Instance"
				name:  PlatformController.instance.name
			}]
		}
	}

	for APP, C in AR.claims {
		// The app's own route: its host alone, to its sign-in proxy, which
		// removes a client's identity headers first. Gateway API prefers an
		// exact hostname to the shared listener's wildcard, and no claim may
		// take a platform service's label (Projects.reserved).
		HTTPRoute: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [C.host]
				rules: [{
					filters: [{
						type: "RequestHeaderModifier"
						requestHeaderModifier: remove: IdentityHeaders
					}]
					backendRefs: [{name: C.proxy.name, port: AR.proxyPort}]
				}]
			}
		}

		// The app's own client: public, standard flow to the app's callback
		// alone, with PKCE. It gets the realm's default scopes.
		Client: (C.client): {
			metadata: namespace: NS
			spec: {
				clientId:    C.client
				type:        "public"
				description: "App \(APP) on the Machines API"
				instanceRef: PlatformController.instance
				redirectUris: [C.callback]
			}
		}

		// The proxy's own identity, which the waypoint's rules for the app
		// name. It calls no Kubernetes API.
		ServiceAccount: (C.proxy.name): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}

		// The app's sign-in proxy, one replica, as the board's: the image
		// kagent's runs (OAuth2Proxy), the chart's user, probes and security
		// context. The cookie secret is generated (below) and the private
		// root is trust-manager's ConfigMap.
		Deployment: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				replicas: 1
				selector: matchLabels: C.proxy.pods
				template: {
					metadata: labels: C.proxy.pods
					spec: {
						serviceAccountName:           C.proxy.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    2000
							runAsGroup:   2000
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "oauth2-proxy"
							image: OAuth2Proxy.image
							args: (#ProxyArgs & {"C": C}).out
							env: [
								{
									name: "OAUTH2_PROXY_COOKIE_SECRET"
									valueFrom: secretKeyRef: {name: C.proxy.cookie, key: "cookie-secret"}
								},
								{name: "SSL_CERT_FILE", value: "\(CAMount)/\(PrivateCA.bundleKey)"},
							]
							ports: [{name: "http", containerPort: AR.proxyPort, protocol: "TCP"}]
							livenessProbe: httpGet: {path: "/ping", port: "http"}
							readinessProbe: httpGet: {path: "/ready", port: "http"}
							volumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
					}
				}
			}
		}

		Service: (C.proxy.name): {
			metadata: namespace: NS
			spec: {
				selector: C.proxy.pods
				ports: [{name: "http", port: AR.proxyPort, targetPort: AR.proxyPort, protocol: "TCP"}]
			}
		}

		// The proxy's cookie secret, 32 letters and digits, generated here,
		// where only platform owners read Secrets, one for each app.
		(#GeneratedSecret & {
			name:      C.proxy.cookie
			namespace: NS
			generator: spec: secretKeys: ["cookie-secret"]
		}).resources
	}
}

// OnAppRoles is the server's app plane (MachinesAPI.appRoles), when enabled;
// empty otherwise: MACHINES_API_APP_LISTEN, and the port apps on the
// container, which the app plane's Service names.
let OnAppRoles = {
	let Set = {
		env: [{name: "MACHINES_API_APP_LISTEN", value: ":\(AR.port)"}]
		containerPorts: [{name: "apps", containerPort: AR.port}]
	}
	env: [if AR.enabled for X in Set.env {X}]
	containerPorts: [if AR.enabled for X in Set.containerPorts {X}]
}

// Env is the server's configuration (cmd/machines-api at the release). It is
// the environment rather than flags, so a release older than the one that
// reads a setting still starts: the server refuses an unknown flag and
// ignores an unknown variable.
//
//   - MACHINES_API_LISTEN, the plain HTTP port, since TLS ends at the gateway.
//   - MACHINES_API_ISSUER, the cluster's ServiceAccount issuer. It must be
//     set: the server refuses to start without one.
//   - MACHINES_API_ISSUER_CA_FILE and MACHINES_API_ISSUER_TOKEN_FILE, the CA
//     the issuer's certificate is checked against and the bearer of calls
//     to the issuer's host, both from the pod's ServiceAccount mount.
//   - MACHINES_API_AUDIENCE, the aud every token must carry.
//   - MACHINES_API_SERVICE_ACCOUNT, the one ServiceAccount name a token may
//     be for.
//   - MACHINES_API_ORGANIZATION, the slug of the one organization flyctl is
//     shown.
//   - MACHINES_API_APP_DOMAIN, the domain each app answers in, for the
//     hostname the server reports. Releases before the one that reads it
//     ignore it.
//   - MACHINES_API_RULES_FILE, the guard rails' JSON from the ConfigMap
//     MachinesAPI.rulesConfigMap, mounted read-only at
//     MachinesAPI.rulesDir. Releases before the one that reads it ignore it.
let Env = list.Concat([Base, OnSubstrate.env, OnRequestPath.env, OnWorkerLogs.env, OnSecrets.env, OnRegistryFront.env, OnAppRoles.env])

let Base = [
	{name: "MACHINES_API_LISTEN", value: ":\(MA.port)"},
	{name: "MACHINES_API_ISSUER", value: MA.issuer},
	{name: "MACHINES_API_ISSUER_CA_FILE", value: "\(SATokenDir)/ca.crt"},
	{name: "MACHINES_API_ISSUER_TOKEN_FILE", value: "\(SATokenDir)/token"},
	{name: "MACHINES_API_AUDIENCE", value: MA.audience},
	{name: "MACHINES_API_SERVICE_ACCOUNT", value: MA.appServiceAccount},
	{name: "MACHINES_API_ORGANIZATION", value: MA.organization},
	{name: "MACHINES_API_APP_DOMAIN", value: MA.appDomain},
	{name: "MACHINES_API_RULES_FILE", value: MA.rulesFile},
]

// RulesJSON is MachinesAPI.rules as the server reads them.
let RulesJSON = json.Marshal(MA.rules)

let RulesMounts = [{name: "rules", mountPath: MA.rulesDir, readOnly: true}]
let RulesVolumes = [{name: "rules", configMap: name: MA.rulesConfigMap}]

// OnSubstrate is what the server needs to answer the Machine calls, each
// Machine an actor in its app's atespace (MachinesAPI.substrate), on a cluster
// that pins the release's init helper (MachinesAPI.initImage); empty
// otherwise, and the server answers no Machine call.
//
//   - The volume api: the pod's own ServiceAccount token for Substrate's API,
//     for the ten minutes that are the shortest the API server issues, which
//     the kubelet rotates in place and the server reads for each call; and
//     the servicedns signer's live trust bundle, which the API server's
//     certificate chains to, as the atespace hook Job projects them
//     (#AteAPIJob). The API server's NetworkPolicy admits the pod by its
//     namespace's label (Substrate.api.access, on the namespace above).
//   - The volume private-ca: trust-manager's bundle of the private root,
//     which the cluster's Quay's certificate chains to.
//   - MACHINES_API_SUBSTRATE_ADDRESS, _CA_FILE and _TOKEN_FILE, the API.
//   - MACHINES_API_INIT_IMAGE, the init helper's image by digest.
//   - MACHINES_API_REGISTRIES and MACHINES_API_REGISTRY_CA_FILE, the
//     registries an image may come from and the root their certificates
//     chain to.
//   - MACHINES_API_WORKER_SELECTOR, every template's worker selector.
//   - MACHINES_API_APPS, the opted-in claims, reconciled at startup.
let OnSubstrate = {

	let S = MA.substrate
	let Selector = [for K, V in MA.workerSelector {"\(K)=\(V)"}]
	let Set = {
		env: [
			{name: "MACHINES_API_SUBSTRATE_ADDRESS", value: S.address},
			{name: "MACHINES_API_SUBSTRATE_CA_FILE", value: S.ca},
			{name: "MACHINES_API_SUBSTRATE_TOKEN_FILE", value: S.token},
			{name: "MACHINES_API_INIT_IMAGE", value: MA.initImage},
			{name: "MACHINES_API_REGISTRIES", value: strings.Join(MA.registries, ",")},
			{name: "MACHINES_API_REGISTRY_CA_FILE", value: MA.registryCAFile},
			{name: "MACHINES_API_WORKER_SELECTOR", value: strings.Join(list.SortStrings(Selector), ",")},
			{name: "MACHINES_API_APPS", value: strings.Join(MA.apps, ",")},
		]
		mounts: [
			{name: "api", mountPath: S.dir, readOnly: true},
			{name: "private-ca", mountPath: MA.registryCADir, readOnly: true},
		]
		volumes: [
			{
				name: "api"
				projected: sources: [
					{serviceAccountToken: {
						audience:          Substrate.api.audience
						expirationSeconds: 600
						path:              S.tokenFile
					}},
					{clusterTrustBundle: {
						signerName: Substrate.signers.serviceDNS
						labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
						path: S.caFile
					}},
				]
			},
			{
				name: "private-ca"
				configMap: name: PrivateCA.bundle
			},
		]
	}

	// Empty unless MA.initImage != _|_; Set has no default to fall back to, so a
	// conflict in it fails the render.
	let On = MA.initImage != _|_
	env: [if On for X in Set.env {X}]
	mounts: [if On for X in Set.mounts {X}]
	volumes: [if On for X in Set.volumes {X}]
}

// OnWorkerLogs is the server's pointer at the worker pods' logs, for fly logs
// (MachinesAPI.workerLogs), when enabled; empty otherwise. The ring of lines
// it keeps for each app takes the server's defaults, a thousand lines and a
// MiB.
//
//   - MACHINES_API_WORKER_LOG_NAMESPACE, the pool's namespace.
//   - MACHINES_API_WORKER_LOG_SELECTOR, the pool's pods' label, for a
//     release before byPool; from it the server follows the pools
//     MACHINES_API_WORKER_SELECTOR matches.
//   - MACHINES_API_WORKER_LOG_CONTAINER, their worker container.
let OnWorkerLogs = {
	let W = MA.workerLogs
	let Set = {
		env: [
			{name: "MACHINES_API_WORKER_LOG_NAMESPACE", value: W.namespace},
			if !W.byPool {{name: "MACHINES_API_WORKER_LOG_SELECTOR", value: W.selector}},
			{name: "MACHINES_API_WORKER_LOG_CONTAINER", value: W.container},
		]
	}
	env: [if W.enabled for X in Set.env {X}]
}

// OnSecrets is the server's secrets listener and its pointer at Substrate's
// actor JWT issuer (MachinesAPI.secrets), when enabled; empty otherwise.
//
//   - MACHINES_API_SECRETS_URL, the URL the init helper calls and the egress
//     rule names, and MACHINES_API_SECRETS_LISTEN, its port in the pod.
//   - MACHINES_API_ACTOR_ISSUER and _CA_FILE, the issuer and the servicedns
//     bundle its certificate chains to, already in the volume api
//     (OnSubstrate), which needs initDigest as secrets does.
//   - MACHINES_API_ACTOR_AUDIENCE, the audience of the actor's JWT.
//   - The port secrets on the container and the Service. No route names it,
//     so the ingress gateway never reaches it.
let OnSecrets = {
	let S = MA.secrets
	let Set = {
		env: [
			{name: "MACHINES_API_SECRETS_URL", value: S.url},
			{name: "MACHINES_API_SECRETS_LISTEN", value: ":\(S.port)"},
			{name: "MACHINES_API_ACTOR_ISSUER", value: S.issuer},
			{name: "MACHINES_API_ACTOR_ISSUER_CA_FILE", value: MA.substrate.ca},
			{name: "MACHINES_API_ACTOR_AUDIENCE", value: S.audience},
		]
		containerPorts: [{name: "secrets", containerPort: S.port}]
		servicePorts: [{name: "secrets", port: S.port, targetPort: "secrets"}]
	}
	env: [if S.enabled for X in Set.env {X}]
	containerPorts: [if S.enabled for X in Set.containerPorts {X}]
	servicePorts: [if S.enabled for X in Set.servicePorts {X}]
}

// OnRegistryFront is the server's pointer at the claims' robot Secrets
// (MachinesAPI.registryFront), when enabled; empty otherwise.
//
//   - MACHINES_API_ROBOT_NAMESPACE, the server's own namespace, where the
//     Secrets are, and MACHINES_API_ROBOT_SECRET, their name with {app} for
//     the claim. Set, the server fronts the registry on its /v2/ paths.
//   - MACHINES_API_HOST, the registry host flyctl names, the server's own,
//     unless the request path has set it already.
//
// The route needs nothing more for a large layer. On marina the ingress
// gateway's route to the server, as istiod renders this HTTPRoute, has its
// timeout off (0s) and the listener's stream idle timeout off (0s), and
// nothing buffers a request body, so a layer streams through as long as it
// takes; the default retry policy buffers a body only while a retry could
// still be made, and gives the retry up, not the request, past its buffer.
// Quay's own route is the same, which a docker push to Quay already
// crosses. The server streams each body to Quay without holding it.
let OnRegistryFront = {
	let F = MA.registryFront
	let Set = {
		env: [
			{name: "MACHINES_API_ROBOT_NAMESPACE", value: NS},
			{name: "MACHINES_API_ROBOT_SECRET", value: F.secretPattern},
			if !MA.requestPath {{name: "MACHINES_API_HOST", value: MA.host}},
		]
	}
	env: [if F.enabled for X in Set.env {X}]
}

// OnRequestPath is what the server needs on each app's request path
// (MachinesAPI.requestPath, MachinesAPI.router); empty otherwise.
//
//   - The volume router: the server's pod certificate from Substrate's pod
//     identity signer, whose SPIFFE ID (MachinesAPI.spiffeID) the substrate
//     component puts on the router's allowed list, as a credential bundle,
//     and the servicedns signer's live trust bundle, which the router's
//     certificate chains to, as the router's README sets a client in the
//     cluster up (cmd/atenet/internal/router, "Common setups"). The kubelet
//     rotates the certificate in place and the server reads it again. The
//     volume is a JSON patch of the Deployment, since the Kubernetes schema
//     the CUE is checked against has no podCertificate projection.
//   - MACHINES_API_ROUTER_ADDRESS, _CA_FILE and _CREDENTIAL_FILE, the
//     router.
//   - MACHINES_API_HOST, the server's own host, whose requests stay the
//     API's although it is one label under the app domain.
//
// The idle window and the wake timeout keep the server's defaults, five
// minutes and two.
let OnRequestPath = {

	let R = MA.router
	let Set = {
		env: [
			{name: "MACHINES_API_ROUTER_ADDRESS", value: R.address},
			{name: "MACHINES_API_ROUTER_CA_FILE", value: R.ca},
			{name: "MACHINES_API_ROUTER_CREDENTIAL_FILE", value: R.credential},
			{name: "MACHINES_API_HOST", value: MA.host},
		]
		mounts: [{name: "router", mountPath: R.dir, readOnly: true}]
		patches: [{
			target: {
				group:     "apps"
				kind:      "Deployment"
				name:      Name
				namespace: NS
			}
			patch: yaml.Marshal([{
				op:   "add"
				path: "/spec/template/spec/volumes/-"
				value: {
					name: "router"
					projected: sources: [
						{podCertificate: {
							signerName:           Substrate.signers.podIdentity
							keyType:              "ECDSAP256"
							credentialBundlePath: R.credentialFile
						}},
						{clusterTrustBundle: {
							signerName: Substrate.signers.serviceDNS
							labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
							path: R.caFile
						}},
					]
				}
			}])
		}]
	}

	// Empty unless MA.requestPath; Set has no default to fall back to, so a
	// conflict in it fails the render.
	let On = MA.requestPath
	env: [if On for X in Set.env {X}]
	mounts: [if On for X in Set.mounts {X}]
	patches: [if On for X in Set.patches {X}]
}
