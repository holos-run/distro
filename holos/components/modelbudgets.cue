package holos

import "list"

// ModelsOffered is what the cluster offers of models, #Cluster.capabilities.models. A
// cluster that offers no capability has none, so ModelBudgets, ModelMasks and
// ModelReads hold there too, and allow nothing.
ModelsOffered: {
	if Cluster.capabilities != _|_ {Cluster.capabilities.models}
	if Cluster.capabilities == _|_ {
		providers: {}
		budgets: projects: {}
		prices: {}
		masks: {}
		unread: {}
	}
}

// ModelBudgets is what each project may spend on models in a day, on a cluster that
// names model-budgets (a-daily-budget-for-each-project, Model_Use_Within_Bounds). The
// amounts are in Git, beside the projects' models (#Cluster.capabilities.models.budgets).
// The owners of a project can hold one app or agent to a share of it (ModelShares).
//
// Envoy's rate limit service keeps the counts, in a Valkey that writes them to a
// volume, so that they last through a restart. The model gateway (AgentGateway) asks
// before a call whether anything is left, and adds the cost of the call after the
// answer. So calls that are on their way can go over a budget by a little. The cost is
// by the list prices that the gateway has, and is no invoice.
//
// A program of holos-run/capabilities, model-budgets, stands before Envoy's service, which
// can refuse a call and not say why. It puts the words into the refusal, and makes a
// count that does not work visible. While the counts are down, every call goes on, and
// the gateway's limits for a minute still hold.
ModelBudgets: {
	enabled: Takes["model-budgets"]

	name:      "model-budgets"
	namespace: name
	labels: "app.kubernetes.io/name": name

	// host is what the gateway asks, on ports.grpc. counts and store are Envoy's service
	// and Valkey, which listen on the pod's loopback. countsHealth is the health of
	// Envoy's service, whose port can also change a count, so the mesh admits nobody.
	host: "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"
	ports: {grpc: 8080, counts: 8081, health: 8082, countsHealth: 8083, metrics: 9090, store: 6379}

	// domain is the name of the budgets in Envoy's service, and header the response
	// header that has the dollars that were left (holos-run/capabilities,
	// internal/modelbudget).
	domain: "models"
	header: "x-holos-budget-left"

	// unitsPerDollar makes the unit of the counts a thousandth of a cent. Each call is
	// rounded up to one. Envoy's service holds a budget of 2^32 - 1 units at most, which
	// is above 42,000 dollars.
	unitsPerDollar: 100000

	// wait is how long the gateway holds a call for the count, in milliseconds, before
	// it lets it go on. The program gives up a little earlier, and says so.
	wait: 300

	let M = ModelsOffered
	contact: ModelReads.contact

	// projects are the budgets, in dollars, of the projects that may use a model.
	projects: {
		for _, V in M.providers for P, _ in V.projects {
			(P): [if M.budgets.projects[P] != _|_ {M.budgets.projects[P]}, M.budgets.default][0]
		}
	}

	// A budget for a project that may use no model is a mistake in its name.
	_budgetProjects: {
		for P, _ in M.budgets.projects {(P): or([for N, _ in projects {N}]) & P}
	}

	// written is the ConfigMap that has the configuration of Envoy's service, which reads
	// it again when it changes. capabilities-controller writes it, from projects and from
	// the shares that the owners of the projects set (ModelShares), and it is not in Git.
	// It names the project's count with the entry project, and the count of an app that has
	// a share with the entry app after it, such as Agent/helper.
	written: {
		"namespace": namespace
		"name":      "\(name)-written"
		key:         "budgets.yaml"
	}

	// priced are the models that the gateway has a price for, by the version of
	// agentgateway and the provider: the names in catalog/model-catalog.json of its
	// source. The gateway counts nothing for a call to a model that has no price, so the
	// render refuses such a model.
	priced: [string]: [string]: [...string]
	priced: "v1.8.1": anthropic: [
		"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2",
		"claude-haiku-4-5", "claude-haiku-4-5-20251001", "claude-haiku-5-5",
		"claude-opus-4-5", "claude-opus-4-5-20251101", "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5",
		"claude-sonnet-4-5", "claude-sonnet-4-5-20250929", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5",
	]

	// catalog has the prices from Git, in the form of the gateway's configuration.
	catalog: {
		providers: {
			for P, L in M.prices {(P): models: {
				for N, R in L {(N): rates: {
					input:      "\(R.input)"
					output:     "\(R.output)"
					cacheRead:  "\(R.cacheRead)"
					cacheWrite: "\(R.cacheWrite)"
					cacheWriteDetails: "1h": "\(R.cacheWrite1h)"
				}}
			}}
		}
	}

	if enabled {
		// Each model needs a price. An error here names a model that has none: give it
		// one in capabilities.models.prices.
		_prices: {
			for P, V in M.providers {(P): {
				let Known = list.Concat([priced[Cluster.pins.agentgateway.version][P], [if M.prices[P] != _|_ for N, _ in M.prices[P] {N}]])
				for _, L in V.projects for N in L {(N): or(Known) & N}
			}}
		}

		let Pin = Cluster.pins.modelBudgets
		images: {
			program: "\(Quay.host)/\(Capabilities.registry.org)/\(Capabilities.registry.repositories.budgets):\(Pin.version)@\(Pin.digest)"
			counts:  "docker.io/envoyproxy/ratelimit:\(Pin.ratelimit.version)@\(Pin.ratelimit.digest)"
			store:   "docker.io/valkey/valkey:\(Pin.valkey.version)@\(Pin.valkey.digest)"
		}
		pullSecret: Capabilities.registry.pullSecret

		// #Limit is the part of the gateway's configuration that asks. project is CEL for
		// the project of the caller, and app for its kind and name. The gateway leaves out
		// the question about the app where app has no value, and still asks about the
		// project.
		#Limit: {
			#project:    string
			#app:        string
			"host":      "\(host):\(ports.grpc)"
			"domain":    domain
			failureMode: "failOpen"
			policies: http: requestTimeout: "\(wait)ms"
			let Project = {key: "project", value: #project}
			descriptors: [for E in [[Project], [Project, {key: "app", value: #app}]] {
				type:    "tokens"
				cost:    "uint(llm.cost.total * \(unitsPerDollar).0 + 0.9999)"
				entries: E
			}]
		}

		// counted is CEL for the gateway's log: whether the budget held for the call. "spent"
		// is of the budget or of the app's share, as the error of the call says.
		// "not counted" is an answered call that the counts did not see. It is empty for
		// a call that has no cost, such as one that was refused for another reason.
		counted: "default(response.headers[\"\(header)\"], \"\") != \"\" ? (response.code == 429 ? \"spent\" : \"counted\") : (default(llm.requestModel, \"\") != \"\" && response.code == 200 ? \"not counted\" : \"\")"
	}
}
