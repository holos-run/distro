package holos

import (
	"list"
	"strings"

	"go.holos.run/distro/holos/providers/apps"
)

// AllProviders are the deployment providers the distro defines, by name,
// enabled on this cluster or not, each its own closed definition that embeds
// the provider core (providers/apps, the Deployment_Provider_Interface
// planning project): machinesAPI, the closed #MachinesAPI
// (components/machines-api.cue), and holosAPI, the closed #HolosAPI
// (components/holos-api.cue), which share nothing (Holos_API interview Q20,
// Q22). The platform reads every
// defined provider's platform where a name must stay free on every cluster,
// whether or not it enables the provider, as a zone's label is
// (Projects.reserved, components/project.cue), and only the enabled ones'
// everywhere else (ProviderPlatforms).
AllProviders: apps.#Providers & {
	machinesAPI: MachinesAPI
	holosAPI:    HolosAPI
}

// ProviderEnabled says, for each defined provider, whether this cluster
// enables it: a provider is enabled on a cluster that names its component,
// machines-api's on a cluster that names machines-api, and holos-api's on a
// cluster whose pin enables it, which then names holos-api (HolosAPI.enabled).
ProviderEnabled: {
	machinesAPI: Takes["machines-api"]
	holosAPI:    HolosAPI.enabled
}

// Providers are the deployment providers this cluster enables, and their app
// kinds, held to the provider interface: each provider's #Platform is what
// the platform gives it on the cluster, and apps.#Check refuses two providers
// that share any of it, a provider with two default kinds, and two
// providers' kinds whose records share an API group. A kind is declared to
// it where its provider is enabled (AppKinds, components/app-kinds.cue).
Providers: apps.#Check & {
	providers: {for N, P in AllProviders if ProviderEnabled[N] {(N): P}}
	kinds: {for N, K in AppKinds if ProviderEnabled[K.provider] {(N): K}}
}

// ProviderPlatforms are each enabled provider's platform, by the provider's
// name. The platform reads a provider's platform from here where it serves
// every enabled provider rather than one by name: the ingress Gateway's
// listener and wildcard certificate for each provider's zone
// (components/ingress-gateway, components/private-ca.cue), the Substrate
// router's allowed list (components/substrate), and KRO's write guard, which
// keeps each provider's namespace and app namespace label from what KRO
// writes (KRO, kro.cue).
//
// It reads AllProviders and ProviderEnabled, not Providers, so that reading
// a platform never evaluates the check, whose kinds read KRO and machines-api
// in turn.
ProviderPlatforms: {for N, P in AllProviders if ProviderEnabled[N] {(N): P.platform}}

// AllProviderPlatforms are every defined provider's platform, enabled here or
// not (AllProviders).
AllProviderPlatforms: {for N, P in AllProviders {(N): P.platform}}

// ProvidersChecked is whether the cluster's providers pass every rule of
// apps.#Check, and ProvidersFailure, where they do not, the sentence that
// names the rules that fail. The kro component renders its tasks only
// where they pass, and a task whose value is ProvidersFailure otherwise,
// which fails the render with the sentence (components/kro). A rule that fails conflicts
// with true in Providers.checks, so its own sentence is an error that a
// comprehension over the checks passes over: the rules that pass are counted
// instead, and cue export -e Providers.checks ./components/kro prints why
// each other one fails.
ProvidersChecked: len(_providersFailed) == 0
ProvidersFailure: "the cluster's providers fail the rules \(strings.Join(_providersFailed, ", ")) of apps.#Check, so KRO's guard is not rendered: run cue export -e Providers.checks ./components/kro for why (components/providers.cue)"
_providersFailed: [for K, _ in Providers.checks if !list.Contains(_providersPassed, K) {K}]
_providersPassed: [for K, C in Providers.checks if (C & true) != _|_ {K}]

// #MachinesAPI is machines-api as a provider, under the name machinesAPI.
// The rest of the definition is machines-api's own, with the provider core
// it embeds: its server's facts, its platform and its labels
// (components/machines-api.cue), and #Kind, the part of each of its app kinds
// (components/app-kinds.cue).
#MachinesAPI: name: "machinesAPI"

// #HolosAPI is holos-api as a provider, under the name holosAPI. The rest of
// the definition is holos-api's own (components/holos-api.cue). It defines no
// #Kind: its kinds are api.holos.run Kinds, not the provider interface's app
// kinds.
#HolosAPI: name: "holosAPI"
