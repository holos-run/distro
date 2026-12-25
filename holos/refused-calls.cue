@extern(embed)
package holos

// _RefusedCalls is what the capability refused-calls is, on every cluster that
// offers it: how a project finds out why a call was refused, whose address called,
// and what to change (docs/project-access.md, What an owner sees of a refusal). It is
// words alone. The lines are the proxies' (RequestLog, components/istio.cue), the
// collector says whose they are (components/opentelemetry-collector), and the reader
// says who reads them (components/telemetry-reader.cue). Change the instructions
// with any of them. A cluster adds who may use it (providers.holosAPI.capabilities,
// clusters.cue).
_RefusedCalls: {
	displayName: "Refused calls"
	description: "Find out why a call to your service was refused, who called and from which address, and whose network that address is."
	category:    "network"

	instructions: _ @embed(file=refused-calls/SKILL.md, type=text)
}
