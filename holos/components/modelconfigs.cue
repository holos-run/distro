package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// ModelConfigs are the rules of kagent's ModelConfig, which says what model a
// kagent agent uses and where it finds it: a project may point one at the model
// gateway (AgentGateway) and nowhere else, and with no key in it
// (agents-reach-models-through-the-gateway, Model_Use_Within_Bounds).
//
// A project that may use a model may write one, by the same list as a
// ModelAccess: the kind is one more that the capability model-access holds
// (handover). The gateway then says which models the project may use.
//
// The rules hold for kagent's own page and API too, which write as its
// controller, and for KRO, which writes the ModelConfig of a stack of the Holos
// API. ModelProviderConfig stays with the platform.
ModelConfigs: {
	// enabled is where a project can have an agent and the cluster has the gateway.
	// kagent on a cluster without it keeps ModelConfigs with a key of their own.
	enabled: [if Takes.kagent {AgentGateway.enabled}, false][0]

	capability: "model-access"
	resource: {group: "api.kagent.dev", resource: "modelconfigs"}

	// formats are the API formats that an agent may speak to the gateway, by the
	// name that a harness has for it (#Harness.modelFormats): the provider of kagent's
	// that speaks it, the provider's block in the spec, the field in it that has the
	// address, what follows the gateway's address there, and the fields that tune a
	// call, which are free.
	//
	// To add one, first have the gateway serve the format and mask it
	// (AgentGateway.providers, ModelMasks, ModelReads), then add its entry. No rule
	// and no text names a provider beside this list. A format that no model of the
	// cluster speaks is left out of the cluster's rules.
	formats: [#ModelFormat]: {
		provider: string
		block:    string
		address:  string
		path:     *"" | =~"^/"
		tuning: [...string]
	}
	formats: anthropic: {
		provider: "Anthropic"
		block:    "anthropic"
		address:  "baseUrl"
		tuning: ["cacheTTL", "maxTokens", "promptCaching", "temperature", "topK", "topP"]
	}

	// agentInfo is the audience of kagent's own lookup of an agent's identity, which
	// the token has beside the gateway's (go/core/internal/service/agentidentity of
	// kagent).
	agentInfo: "kagent-agent-info"

	if enabled {
		// url is the gateway's address, and audiences whom the token is for.
		url: "http://\(AgentGateway.host)"
		audiences: [AgentGateway.host, agentInfo]

		// served are the formats that some model of the cluster speaks.
		served: {
			for F, V in formats if list.Contains([for P in AgentGateway.used {AgentGateway.providers[P].format}], F) {
				(F): V & {"url": url + V.path}
			}
		}

		// Instead are the fields that a project might write from kagent's own
		// documentation, with what to write in their place. The list of allowed
		// fields refuses them, and each other one.
		let Instead = {
			apiKeySecret:      "take out spec.apiKeySecret and spec.apiKeySecretKey: the gateway has the key, and the agent signs in with spec.actorJwt"
			tokenPassthrough:  "take out spec.tokenPassthrough: the agent signs in with spec.actorJwt, and not with the token of a person"
			defaultHeaders:    "take out spec.defaultHeaders: the gateway sets the headers that the provider needs"
			tls:               "take out spec.tls: the gateway is in the cluster, and its address begins with http"
			allowedNamespaces: "take out spec.allowedNamespaces: each project writes a ModelConfig of its own"
		}

		rules: #KindRules & {
			version: "v1alpha3"
			allowed: list.Concat([
				["spec.provider", "spec.model", "spec.stream", "spec.actorJwt.audiences"],
				[for V in served for T in list.Concat([[V.address], V.tuning]) {"spec.\(V.block).\(T)"}],
			])
			// The gateway checks the token at each call, and Substrate makes a new one
			// before it ends.
			most: "spec.actorJwt.expirationSeconds": 900
			checks: list.Concat([
				// Not in values, since the kind fills in another provider, which has to
				// be refused.
				[{
					let Names = [for V in served {V.provider}]
					expression: "dyn(object).spec.?provider.orValue('') in \(json.Marshal(Names))"
					message:    "spec.provider has to be \(strings.Join(Names, " or ")), and has to be there, since kagent takes another without it"
				}],
				[for V in served {
					expression: "dyn(object).spec.?provider.orValue('') != '\(V.provider)' || dyn(object).spec[?'\(V.block)'][?'\(V.address)'].orValue('') == '\(V.url)'"
					message:    "spec.\(V.block).\(V.address) has to be \(V.url), the model gateway of the cluster"
				}],
				[{
					let A = "dyn(object).spec[?'actorJwt'][?'audiences'].orValue([])"
					expression: "size(\(A)) == \(len(audiences)) && \(json.Marshal(audiences)).all(a, a in \(A))"
					message:    "spec.actorJwt.audiences has to be \(strings.Join(audiences, " and ")), and no other"
				}],
				[for F, M in Instead {
					expression: "!dyn(object).spec[?'\(F)'].hasValue()"
					message:    M
				}],
			])
		}
		handover: (capability): {
			resources: [resource]
			"rules": "\(resource.resource).\(resource.group)": rules
		}
	}

	// handover is what the capability's admission rule (#CapabilityAdmission) gets
	// for the kind, by the capability's ID. The component capabilities adds it to
	// the kinds that the capability has itself.
	handover: [string]: {
		resources: [...]
		rules: {...}
	}
}
