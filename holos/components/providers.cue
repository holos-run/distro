package holos

import (
	"list"
	"strings"

	"go.holos.run/distro/holos/providers/apps"
)

// Providers are the deployment providers this cluster enables, held to the
// provider interface (providers/apps, the Deployment_Provider_Interface
// planning project): each provider's #Platform is what the platform gives it
// on the cluster, and apps.#Check refuses two providers that share any of it.
// The platform reads each enabled provider's platform where it serves every
// provider rather than one: KRO's write guard keeps each provider's own
// namespace and app namespace label from what KRO writes (KRO, kro.cue).
//
// A provider is enabled on a cluster that names its component. machines-api
// is the only provider: it is enabled where the cluster names machines-api,
// and its platform is read from MachinesAPI (machines-api.cue), which it
// changes in nothing.
//
// The kinds are not here yet: machines-api's are AppKinds
// (components/app-kinds.cue), which move to the interface with machines-api
// itself.
Providers: apps.#Check & {
	providers: {
		if Takes["machines-api"] {
			machinesAPI: #MachinesAPIProvider
		}
	}
}

// ProviderPlatforms are each enabled provider's platform, by the provider's
// name. The platform reads a provider's platform from here.
ProviderPlatforms: {for N, P in Providers.providers {(N): P.platform}}

// ProvidersChecked is whether the cluster's providers pass every rule of
// apps.#Check, and ProvidersFailure, where they do not, the sentence that
// names the rules that fail. The kro component renders its artifact only
// where they pass, and ProvidersFailure in its place otherwise, which fails
// the render with the sentence (components/kro). A rule that fails conflicts
// with true in Providers.checks, so its own sentence is an error that a
// comprehension over the checks passes over: the rules that pass are counted
// instead, and cue export -e Providers.checks ./components/kro prints why
// each other one fails.
ProvidersChecked: len(_providersFailed) == 0
ProvidersFailure: "the cluster's providers fail the rules \(strings.Join(_providersFailed, ", ")) of apps.#Check, so KRO's guard is not rendered: run cue export -e Providers.checks ./components/kro for why (components/providers.cue)"
_providersFailed: [for K, _ in Providers.checks if !list.Contains(_providersPassed, K) {K}]
_providersPassed: [for K, C in Providers.checks if (C & true) != _|_ {K}]

// #MachinesAPIProvider is machines-api as a provider, its platform from
// MachinesAPI:
//
//   - gateway: the apps' listener on the ingress Gateway, and the apps' zone,
//     app.<ingress domain>;
//   - namespace: the server's own, machines-api;
//   - appNamespaces: the label the server finds its apps' Namespaces by,
//     machines.holos.run/app, with no prefix, since an app's namespace is
//     the claim's name;
//   - login: the server's own audience, which every token it accepts
//     carries;
//   - substrate: its principal, editor of each opted-in claim's atespace,
//     and, where it is on the apps' request path, its pod certificate's
//     SPIFFE ID, which the router's allowed list takes;
//   - appKindType: the AppKind its kinds render as.
#MachinesAPIProvider: {
	apps.#Provider
	name: "machinesAPI"
	platform: {
		gateway: {
			listener: IngressGateway.listeners.apps
			zone:     MachinesAPI.label
		}
		namespace: MachinesAPI.namespace
		appNamespaces: {
			label:  MachinesAPI.claimObjects.appLabel
			prefix: ""
		}
		login: audience: MachinesAPI.audience
		substrate: {
			principal: MachinesAPI.principal
			if MachinesAPI.requestPath {
				identity: MachinesAPI.spiffeID
			}
		}
		appKindType: {
			apiVersion: "\(MachinesAPI.group)/v1alpha1"
			kind:       "AppKind"
			plural:     "appkinds"
		}
	}
}
