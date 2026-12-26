package holos

import (
	"encoding/json"
	"encoding/yaml"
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
//     A kagent agent of a project needs neither: its ModelConfig names host, and
//     Substrate puts its token in x-api-key, in place of a key (ModelConfigs).
//  3. This gateway checks the token: Substrate's signature (Substrate.issuer), the
//     audience host, and that it is an actor's. A token that Substrate signs for a
//     worker on an actor's behalf is refused. The project is the actor's atespace.
//  4. It checks the project and the model against Git (Capabilities.models), refuses
//     what it cannot read (ModelReads), asks whether the project has anything left of
//     its budget for the day, and the app of its share (ModelBudgets), masks the numbers in the prompt (ModelMasks),
//     takes the token, the cookies and the placeholder off, puts the key on, and sends
//     the request to the provider.
//
// The mesh admits Substrate's egress gateway alone, so no pod can reach it.
//
// Its log, metrics and spans say whose call each was in the words of every other
// record of the platform (the See_What_Runs planning project): Fields.
AgentGateway: {
	enabled: Takes.agentgateway

	name:      "agentgateway"
	namespace: name

	// host is the name that a workload reaches it at, on port, and the audience of
	// the token.
	host: "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"
	port: 80

	// tokenHeader is the header that has the token of a Workload's actor
	// (internal/egress of holos-run/capabilities). agentHeaders are those that have the
	// token of an agent: kagent has it put where the provider's client puts its key
	// (ModelConfigs). The gateway reads the first of them all that is there.
	tokenHeader: "x-holos-actor"
	agentHeaders: ["x-api-key"]

	// ports are the container's. ready is not open to the mesh, and metrics is open
	// to metricsReader alone.
	ports: {http: 8080, metrics: 15020, ready: 15021}

	// metricsReader is the one identity in the mesh that reads the metrics port: the
	// ServiceAccount of the Prometheus that serves the projects. The port has the
	// numbers of every project, so nothing else may read it. While it is not set,
	// nothing does.
	metricsReader?: {namespace: string, serviceAccount: string}
	if Monitoring.projects.enabled {
		metricsReader: {namespace: Monitoring.projects.namespace, serviceAccount: Monitoring.projects.object}
	}

	// traces is where the spans go, the host and port of an OpenTelemetry collector
	// that takes OTLP over HTTP. While it is not set, the gateway makes none. A span of
	// a failed call has the error in the message of its status, which can quote the
	// prompt or the answer, and the gateway has no setting that takes it out: the
	// collector must drop that message before a store has it.
	traces?: {host: string}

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
	// files and batches, which are the whole account's and not a project's. The path
	// /v1/messages/count_tokens stays closed: it sends the whole prompt, and the
	// gateway does not mask it. format is the API format that it speaks, by which a
	// kagent agent finds it (ModelConfigs.formats).
	providers: [string]: {
		format: #ModelFormat
		secret: string
		key:    string
		paths: [string, ...string]
	}
	providers: anthropic: {
		format: "anthropic"
		secret: "anthropic-api-key"
		key:    "ANTHROPIC_API_KEY"
		paths: ["/v1/messages", "/v1/models"]
	}

	if enabled {
		let Pin = Cluster.pins.agentgateway
		image: "cr.agentgateway.dev/agentgateway:\(Pin.version)@\(Pin.digest)"

		// Used are the providers that a project may use.
		let M = Capabilities.models
		let Used = [for P, V in M.providers if len(V.projects) > 0 {P}]
		used: Used

		let Actor = "jwt[\"actor.ate.dev\"]"
		let Project = "\(Actor).atespace"

		// Fields say whose call it was, as CEL over the token that Substrate signed.
		//
		// client.service.name is the Workload, under the name that the log collector
		// gives the Workload's own records (Monitoring.logs.cutName): its actor's name
		// without workload-, or whole when the actor's name was cut and ends in a hash.
		// On a cluster with caller-lookup (CallerLookup), it is the name that
		// caller-lookup gives, if it gives one: the agent of a session, and the
		// whole name of a Workload whose actor's name was cut. The log collector has a
		// cut name still (Monitoring.logs.cutName), so join such records by
		// ate.actor.name. A Workload and an agent of one name are one here. extauthz.kind
		// tells them apart, and extauthz.name is empty for a caller that was not asked
		// about.
		//
		// It is empty for every other actor. A session of a kagent agent has a name of
		// its own, which is no name of an app, and must not stand here.
		//
		// A call without a good token has them empty: a metric would otherwise say
		// "unknown", which could be a project's name.
		let Name = "\(Actor).actorName"
		let Fields = {
			"holos.project": "coalesce(\(Project), \"\")"
			"client.service.name": "coalesce(" + [if CallerLookup.enabled {"extauthz.name, "}, ""][0] + "\(Name).startsWith(\"workload-\") ? (\(Name).matches(\(json.Marshal(Monitoring.logs.cutName))) ? \(Name) : \(Name).stripPrefix(\"workload-\")) : \"\", \"\")"
		}

		// Whole is CEL for whether the actor's name has the whole name of a Workload.
		// App is the kind and the name of the caller, as a share of the budget names it
		// (ModelShares). It is an error, or "/", for a caller without a known name, and
		// then only the project's budget holds.
		let Whole = "\(Name).startsWith(\"workload-\") && !\(Name).matches(\(json.Marshal(Monitoring.logs.cutName)))"
		let App = "\(Whole) ? \"Workload/\" + \(Name).stripPrefix(\"workload-\") : " + [if CallerLookup.enabled {"extauthz.kind + \"/\" + extauthz.name"}, "\"/\""][0]

		// The log and the spans have the actor too, which is the only name that a
		// session of an agent has here. It stays off the metrics, as user.id does,
		// since each new value makes a new series.
		let Records = {
			Fields
			"ate.actor.name": Name
		}

		// data is the configuration, which it reads again when it changes. Only a
		// change under config: needs a new pod, which the Deployment makes. The gateway
		// expands $NAME from its environment in the whole file, so the file is made
		// with each $ doubled (file).
		data: {
			config: {
				statsAddr:     "0.0.0.0:\(ports.metrics)"
				readinessAddr: "0.0.0.0:\(ports.ready)"
				// No text of a prompt or of an answer is in the log. The gateway writes
				// it in two places, when it cannot parse one: the field error of the
				// call, which quotes a part, and a warning of agent_llm, which has the
				// first 1024 bytes. The field reason still says what kind of failure it was.
				logging: {
					format: "json"
					level:  "info,agent_llm=off"
				}
				// The prices in Git, for models that the gateway has no price for.
				if ModelBudgets.enabled && len(ModelBudgets.catalog.providers) > 0 {
					modelCatalog: [{inline: ModelBudgets.catalog}]
				}
				metrics: fields: add: {
					for K, V in Fields {(strings.Replace(K, ".", "_", -1)): V}
				}
			}
			frontendPolicies: {
				accessLog: {
					add: {
						Records

						// What was masked, by the name of its kind, and never the text.
						"holos.masked": ModelMasks.masked

						// Why a call was refused for what it holds, by the name of the
						// reason. Empty when it was not.
						"holos.refused": ModelReads.refused

						// Whether the call was held to its project's budget for the day and to
						// its app's share.
						if ModelBudgets.enabled {
							"holos.budget": ModelBudgets.counted
						}
					}
					remove: ["error"]
				}
				if traces != _|_ {
					tracing: {
						host:     traces.host
						protocol: "http"
						// Without it, only a call that brings a sampled trace has a span.
						randomSampling: "true"
						attributes:     Records
					}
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
						location: expression: "default(" + strings.Join([for H in list.Concat([[tokenHeader], agentHeaders]) {"request.headers[\(json.Marshal(H))]"}], ", ") + ")"
						issuer: Substrate.issuer
						audiences: [host]
						jwks: url: "\(Substrate.issuer)/openid/v1/jwks"
					}
					authorization: rules: [{
						require: "\"actor.ate.dev\" in jwt && !(\"worker-for-actor.ate.dev\" in jwt) && jwt.sub == \"actor/\" + \(Project) + \"/\" + \(Actor).actorName"
					}, {
						require: "request.path in \(json.Marshal(list.SortStrings(list.FlattenN([for P in Used {providers[P].paths}], 1))))"
					}]
					// It asks about the actors alone whose name does not say it, so a plain
					// Workload never waits. A fault, or no answer in time, lets the call
					// go on. This runs after jwtAuth and before the limits.
					if CallerLookup.enabled {
						extAuthz: conditional: [{
							condition: "!coalesce(\(Whole), true)"
							host:      "\(CallerLookup.host):\(CallerLookup.ports.grpc)"
							protocol: grpc: {}
							failureMode:           "allow"
							includeRequestHeaders: CallerLookup.headers
							policies: http: requestTimeout: "\(CallerLookup.gatewayOut)ms"
						}]
					}

					// Each project has a bucket of its own of each. The tokens of an
					// answer are counted after it, so one answer can go over.
					localRateLimit: [for TYPE, N in {requests: M.limits.requestsPerMinute, tokens: M.limits.tokensPerMinute} {
						type:          TYPE
						maxTokens:     N
						tokensPerFill: N
						fillInterval:  "60s"
						key:           Project
					}]
					// The budget for the day, and the app's share of it. It is asked after the
					// limits for a minute.
					if ModelBudgets.enabled {
						remoteRateLimit: ModelBudgets.#Limit & {#project: Project, #app: App}
					}

					// The refusals come after the masks, whose results the log finds by
					// their place.
					guardrails: request: list.Concat([ModelMasks.guards, ModelReads.guards])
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
						// Not authorization or x-api-key, which can have an agent's token:
						// the gateway replaces them with the key, and this runs before that.
						requestHeaders: remove: [tokenHeader, "cookie"]
						transformation: {
							for F, E in ModelMasks.transformation if F != "messages" {(F): E}
							messages: ModelReads.messages
						}
					}]
			}
		}
		file: strings.Replace(yaml.Marshal(data), "$", "$$", -1)
	}
}

// A model name is a key of the gateway's, so two providers cannot have the same.
_modelNames: {
	if AgentGateway.enabled
	for P, V in Capabilities.models.providers for _, L in V.projects for N in L {
		(strings.ToLower(N)): P
	}
}
