package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// AgentGateway is the model gateway: an agentgateway that holds the keys of the
// model providers, so that an app of a project uses a model and never has a key
// (modelaccess-with-agentgateway, Capabilities_And_Controls). It is the provider
// agentgateway of the capability model-access. It is a gateway of its own, apart
// from the one that Agent Substrate runs for its actors' egress.
//
// The way of a request:
//
//  1. A project makes a ModelAccess, and capabilities-controller gives it a
//     connection: host, and a Secret with a placeholder for the key.
//  2. A Workload that names the connection sends its request to host. Substrate's
//     egress gateway takes away the header tokenHeader that the app may have set,
//     and puts there the token that Substrate signs for the actor, for host alone
//     and for five minutes.
//  3. This gateway checks the token: Substrate's signature (Substrate.issuer), the
//     audience host, and that it is an actor's. A token that Substrate signs for a
//     worker on an actor's behalf is refused. The project is the actor's atespace.
//  4. It checks the project and the model against Git (Capabilities.models), takes
//     the token, the cookies and the placeholder off, puts the key on, and sends
//     the request to the provider.
//
// The mesh admits Substrate's egress gateway alone, so no pod can reach it.
AgentGateway: {
	enabled: Takes.agentgateway

	name:      "agentgateway"
	namespace: name

	// host is the name that a workload reaches it at, on port, and the audience of
	// the token.
	host: "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"
	port: 80

	// tokenHeader is the header that has the actor's token (internal/egress of
	// holos-run/capabilities).
	tokenHeader: "x-holos-actor"

	// ports are the container's. metrics and ready are not open to the mesh.
	ports: {http: 8080, metrics: 15020, ready: 15021}

	// dirs are where the pod has its configuration, the keys and Substrate's trust
	// bundle.
	dirs: {
		config: "/etc/agentgateway"
		keys:   "/var/run/agentgateway/keys"
		issuer: "/var/run/agentgateway/issuer"
	}

	// providers are the model providers that it knows: the platform's Secret that
	// has the key (SecretsManager.platform), and the paths of the provider's API
	// that a project may call. The key opens more of the API than that, such as
	// files and batches, which are the whole account's and not a project's.
	providers: [string]: {
		secret: string
		key:    string
		paths: [string, ...string]
	}
	providers: anthropic: {
		secret: "anthropic-api-key"
		key:    "ANTHROPIC_API_KEY"
		paths: ["/v1/messages", "/v1/messages/count_tokens", "/v1/models"]
	}

	if enabled {
		let Pin = Cluster.pins.agentgateway
		image: "cr.agentgateway.dev/agentgateway:\(Pin.version)@\(Pin.digest)"

		// Used are the providers that a project may use.
		let M = Capabilities.models
		let Used = [for P, V in M.providers if len(V.projects) > 0 {P}]
		used: Used

		// data is the configuration, which it reads again when it changes. Only a
		// change under config: needs a new pod.
		let Actor = "jwt[\"actor.ate.dev\"]"
		let Project = "\(Actor).atespace"
		data: {
			config: {
				statsAddr:     "0.0.0.0:\(ports.metrics)"
				readinessAddr: "0.0.0.0:\(ports.ready)"
				logging: format: "json"
				// Each count of requests and of tokens has the project.
				metrics: fields: add: project: Project
			}
			frontendPolicies: {
				accessLog: add: {
					project: Project
					actor:   "\(Actor).actorName"
					// The names that every log record of the platform has
					// (Monitoring.logs.sharedServices).
					"holos.project":       Project
					"client.service.name": "\(Actor).actorName"
				}
				// The largest request, 32 MiB, as the provider's own limit.
				http: maxBufferSize: 33554432
			}
			gateways: default: {
				port:     ports.http
				protocol: "HTTP"
			}
			llm: {
				policies: {
					jwtAuth: {
						mode: "strict"
						location: header: name: tokenHeader
						issuer: Substrate.issuer
						audiences: [host]
						jwks: url: "\(Substrate.issuer)/openid/v1/jwks"
					}
					authorization: rules: [{
						require: "\"actor.ate.dev\" in jwt && !(\"worker-for-actor.ate.dev\" in jwt) && jwt.sub == \"actor/\" + \(Project) + \"/\" + \(Actor).actorName"
					}, {
						require: "request.path in \(json.Marshal(list.SortStrings(list.FlattenN([for P in Used {providers[P].paths}], 1))))"
					}]
					// Each project has a bucket of its own of each. The tokens of an
					// answer are counted after it, so one answer can go over.
					localRateLimit: [for TYPE, N in {requests: M.limits.requestsPerMinute, tokens: M.limits.tokensPerMinute} {
						type:          TYPE
						maxTokens:     N
						tokensPerFill: N
						fillInterval:  "60s"
						key:           Project
					}]
				}
				models: [for P in Used
					let By = M.providers[P].projects
					for MODEL in list.SortStrings([for N, _ in {for _, L in By for N in L {(N): true}} {N}]) {
						name:     MODEL
						provider: P
						params: apiKey: file: "\(dirs.keys)/\(P)"
						tls: root: "/etc/ssl/certs/ca-certificates.crt"
						authorization: rules: [{
							require: "\(Project) in \(json.Marshal([for NAME, L in By if list.Contains(L, MODEL) {NAME}]))"
						}]
						// Not authorization or x-api-key: the gateway replaces them
						// with the key, and this runs before that.
						requestHeaders: remove: [tokenHeader, "cookie"]
					}]
			}
		}
	}
}

// A model name is a key of the gateway's, so two providers cannot have the same.
_modelNames: {
	if AgentGateway.enabled
	for P, V in Capabilities.models.providers for _, L in V.projects for N in L {
		(strings.ToLower(N)): P
	}
}
