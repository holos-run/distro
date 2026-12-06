package apps

import (
	"list"
	"strings"
)

let AppSurface = #App

// #Check is a cluster's providers and app kinds, as the root package unifies
// them, and the rules that hold between them:
//
//   - a kind's provider is one of the cluster's providers, and its provider
//     part is that provider's #Kind;
//   - a provider has at most one default kind (interview Q16);
//   - kind names are one space on the cluster, so two providers never
//     offer a kind of one name;
//   - no two providers share a namespace, a listener, a zone, an app
//     namespace label, a login audience, a Substrate principal or
//     identity, or an app kind type (interview Q8);
//   - no two providers' kinds have records in one API group, nor in the
//     group of another provider's app kind type, since admission and the
//     KRO guard tell a provider's records by their group;
//   - a kind names creators only where its provider has a login audience;
//   - no provider's app namespace prefix starts another's, and at most one
//     provider has no prefix;
//   - no provider's own namespace starts with a provider's app namespace
//     prefix, its own included, since an app of that provider could be
//     named for the rest of it.
//
// Each rule that fails is a sentence in checks, which conflicts with true
// and fails cue vet.
#Check: {
	providers: #Providers
	kinds: [NAME=string]: #AppKind & {name: NAME}

	let Providers = providers
	let Kinds = kinds
	let Names = [for N, _ in providers {N}]
	kinds: [string]: {
		provider: or(Names)
		let P = Providers[provider]
		if P.#Kind != _|_ {providers: (provider): P.#Kind}
		if P.#Kind == _|_ {providers: (provider): close({})}
	}

	// #App is an app on the cluster: its kind is one of the cluster's kinds,
	// and its provider is its kind's. Where the provider makes namespaces,
	// the app's name leaves room for its prefix in 63 characters. The app's
	// name meets its provider's #AppName too.
	#App: AppSurface & {
		kind: or([for N, _ in Kinds {N}])
		provider: Kinds[kind].provider
		let NS = Providers[provider].platform.appNamespaces
		if NS != _|_ {name: strings.MaxRunes(63 - len(NS.prefix))}
		name: Providers[provider].#AppName
	}

	// defaults is each provider's default kind, where it has one.
	defaults: {
		for P, _ in providers {
			let D = [for N, K in kinds if K.provider == P && K.default {N}]
			if len(D) == 1 {(P): D[0]}
		}
	}

	// prefixes are every provider's app namespace prefix but the empty one.
	// The root package refuses a claim, or an app of the provider with no
	// prefix, whose name starts with one of them, since its namespace could
	// be another provider's app's.
	let Prefixes = {for N, P in providers if P.platform.appNamespaces != _|_ {(N): P.platform.appNamespaces.prefix}}
	prefixes: list.SortStrings([for _, X in Prefixes if X != "" {X}])

	// reserved are every provider's own namespace. Where a provider has no
	// app namespace prefix, its app's namespace is the app's name, which
	// #Check cannot see: the root package must refuse a claim, or an app of
	// that provider, named for one of these, as it refuses one named for a
	// prefix above.
	let Namespaces = {for N, P in providers if P.platform.namespace != _|_ {(N): P.platform.namespace}}
	reserved: list.SortStrings([for _, X in Namespaces {X}])

	// The platform facts no two providers share.
	let Facts = {
		for N, P in providers {
			(N): {
				let F = P.platform
				if F.namespace != _|_ {namespace: F.namespace}
				if F.gateway != _|_ {
					listener: F.gateway.listener
					zone:     F.gateway.zone
				}
				if F.appNamespaces != _|_ {"app namespace label": F.appNamespaces.label}
				if F.login != _|_ {"login audience": F.login.audience}
				if F.substrate.principal != _|_ {"Substrate principal": F.substrate.principal}
				if F.substrate.identity != _|_ {"Substrate identity": F.substrate.identity}
				if F.appKindType != _|_ {"app kind type": "\(F.appKindType.plural).\(strings.Split(F.appKindType.apiVersion, "/")[0])"}
			}
		}
	}

	// Holders are the providers that hold each value of each platform fact,
	// by fact and value. The rule that no two share one reads these rather
	// than looking one provider's fact up in another's: in the kro
	// component's render, which reads the checks (ProvidersChecked,
	// components/providers.cue), CUE v0.17 reports that lookup as a cyclic
	// reference, or an incomplete value, once a cluster has two providers.
	let Holders = {for N, FS in Facts for F, V in FS {(F): (V): (N): true}}

	// The API groups of each provider's records and app kind type.
	let Groups = {
		for N, K in kinds if K.record != _|_ {(strings.Split(K.record.apiVersion, "/")[0]): (K.provider): true}
		for N, P in providers if P.platform.appKindType != _|_ {
			(strings.Split(P.platform.appKindType.apiVersion, "/")[0]): (N): true
		}
	}

	checks: {
		for P, _ in providers {
			let D = [for N, K in kinds if K.provider == P && K.default {N}]
			if len(D) > 1 {
				"\(P).default": "provider \(P) has \(len(D)) default kinds, \(strings.Join(list.SortStrings(D), " and ")): a provider has at most one (#Check, providers/apps)"
			}
		}
		for F, VS in Holders for V, NS in VS for A, _ in NS for B, _ in NS if A < B {
			"\(A)+\(B).\(F)": "providers \(A) and \(B) share the \(F) \(V): each provider has its own (#Platform, providers/apps)"
		}
		for A, PA in Prefixes for B, PB in Prefixes if A < B {
			if PA == "" && PB == "" {
				"\(A)+\(B).prefix": "providers \(A) and \(B) both make app namespaces with no prefix: at most one provider shares the claims' names (#Platform, providers/apps)"
			}
			if PA != "" && PB != "" if strings.HasPrefix(PA, PB) || strings.HasPrefix(PB, PA) {
				"\(A)+\(B).prefix": "providers \(A) and \(B) have app namespace prefixes \(PA) and \(PB), and one starts the other, so their namespaces could collide (#Platform, providers/apps)"
			}
		}
		for N, K in kinds if len(K.creators) > 0 if providers[K.provider].platform.login == _|_ {
			"\(N).creators": "kind \(N) names creators, but its provider \(K.provider) has no login audience: a creator client's token carries its provider's audience (#AppKind, providers/apps)"
		}
		for G, PS in Groups {
			let L = list.SortStrings([for P, _ in PS {P}])
			if len(L) > 1 {
				"\(G).group": "providers \(strings.Join(L, " and ")) share the API group \(G) of their records or app kind types: each provider has its own (#AppKind, providers/apps)"
			}
		}
		for A, NA in Namespaces for B, PB in Prefixes if PB != "" if strings.HasPrefix(NA, PB) {
			"\(A)+\(B).namespace": "provider \(A)'s namespace \(NA) starts with provider \(B)'s app namespace prefix \(PB), so an app of \(B) could take it (#Platform, providers/apps)"
		}
		[string]: true
	}
}
