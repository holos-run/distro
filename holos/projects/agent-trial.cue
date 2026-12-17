package projects

// agent-trial and agent-trial-claude (projects/agent-trial-claude.cue) are
// the claims of noor.haddad, a product engineer with no role on the platform
// (people/noor-haddad.cue), for a trial of the Holos Console agent on a
// claim as a product engineer installs it, by kubectl apply -n of the release's console-agent.yaml or
// with a ConsoleAgent in the claim's own manifests. noor.haddad is the one
// member of each, so any other person of the realm is outside them. The
// name is invented.
//
// agent-trial opts in to the Holos API, so noor.haddad makes previews there
// with holos api: stacks of the platform kind onyx-app on layers of the
// kinds onyx-data and onyx-workers, which the project makes through the API,
// as tax-assistant's previews do. The cluster gives its actors the
// credential anthropic-api-key (providers.holosAPI.credentials, clusters.cue
// for marina), which onyx-workers and onyx-app take. The layers' Postgres and
// Valkey run as pods in the namespace, within the default quota.
projects: "agent-trial": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "noor.haddad@bank.internal": _
	holosAPI: true
}
