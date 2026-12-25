package apps

import "strings"

// #Platform is what the distro gives a provider on a cluster (interview Q3,
// Q8). Every field is optional, since a provider outside the cluster, such
// as Heroku, uses almost none of it. It still takes login where it takes
// requests with a verified token: a token of its own audience is how it
// tells its requests from another provider's. The root package reads each
// enabled provider's platform to reserve its zone, guard its namespaces in
// KRO, keep its login audience its own, grant its Substrate principal and
// add its identity to the Substrate router's allowed list. #Check refuses
// two providers that share any of them.
#Platform: {
	// gateway is the provider's own listener on the ingress Gateway, and its
	// zone, <zone>.<ingress domain>, such as workloads for the capabilities' controller. The zone's
	// label is reserved, so no claim takes it.
	gateway?: {
		listener!: #DNSLabel
		zone!:     #DNSLabel
	}

	// namespace is where the provider's own server runs, such as
	// holos-api. It may not start with any provider's app namespace
	// prefix, and the root package reserves it as a name (#Check.reserved).
	namespace?: #DNSLabel

	// appNamespaces are the namespaces the provider makes for its apps. label
	// marks each, such as example.com/app, and KRO may not write it. prefix
	// starts each one's name, which keeps one provider's namespaces apart from
	// another's (#Check). An empty prefix shares the claims' names: at most one
	// provider has one, and it refuses an app name that starts with another's
	// prefix or is a provider's namespace.
	//
	// The prefix starts every other name the provider makes for an app in
	// a space the cluster shares too: a nested composition's
	// cluster-scoped instance, such as a Claim, the app's Keycloak groups,
	// its atespace and its registry organization. Two providers' apps of
	// one name then never take one object.
	appNamespaces?: {
		label!:  #LabelKey
		prefix!: =~"^([a-z]([-a-z0-9]*[a-z0-9])?-)?$" & strings.MaxRunes(32)
	}

	// login is the provider's login client: the aud of the tokens it
	// accepts, which no other provider's client emits.
	login?: audience!: string & !=""

	// substrate is how the provider reaches Substrate, where it does. Each
	// part is optional, and no two providers share either.
	//
	//   - principal is the member the provider is in an atespace's access
	//     policy, with the user: prefix, such as
	//     user:system:serviceaccount:holos-api:holos-api: editor of
	//     each of its apps' atespaces and of no other, so it can make actors
	//     there through the Control API.
	//   - identity is the SPIFFE ID of the provider's pod certificate,
	//     which the router's allowed list takes beside the platform's own
	//     callers, where the provider forwards requests to its apps' actors.
	//
	// A provider whose apps are not actors has neither; one that makes
	// actors but is not on their request path has a principal alone.
	substrate?: {
		principal?: =~"^user:[^ ]+$"
		identity?:  =~"^spiffe://[^ /]+(/[^ ]+)?$"
	}
}
