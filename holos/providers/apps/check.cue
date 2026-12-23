package apps

import (
	"list"
	"strings"
)

// #Check is a cluster's providers, as the root package unifies them, and the
// rules that hold between them:
//
//   - no two providers share a namespace, a listener, a zone, an app
//     namespace label, a login audience, or a Substrate principal or
//     identity (interview Q8);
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

	checks: {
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
		for A, NA in Namespaces for B, PB in Prefixes if PB != "" if strings.HasPrefix(NA, PB) {
			"\(A)+\(B).namespace": "provider \(A)'s namespace \(NA) starts with provider \(B)'s app namespace prefix \(PB), so an app of \(B) could take it (#Platform, providers/apps)"
		}
		[string]: true
	}
}
