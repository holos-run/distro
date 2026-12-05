package apps

import "strings"

// #Platform is what the distro gives a provider on a cluster (interview Q3,
// Q8). Every field is optional, since a provider outside the cluster, such
// as Heroku, uses none of it. The root package reads each enabled
// provider's platform to reserve its zone, guard its namespaces in KRO,
// keep its login audience its own and fill the Substrate router's allowed
// list. #Check refuses two providers that share any of them.
#Platform: {
	// gateway is the provider's own listener on the ingress Gateway, and
	// its zone, <zone>.<ingress domain>, such as app for machines-api. The
	// zone's label is reserved, so no claim takes it.
	gateway?: {
		listener!: #DNSLabel
		zone!:     #DNSLabel
	}

	// namespace is where the provider's own server runs, such as
	// machines-api. It may not start with any provider's app namespace
	// prefix, and the root package reserves it as a name (#Check.reserved).
	namespace?: #DNSLabel

	// appNamespaces are the namespaces the provider makes for its apps.
	// label marks each, such as machines.holos.run/app, and KRO may not
	// write it. prefix starts each one's name, which keeps one provider's
	// namespaces apart from another's (#Check). An empty prefix shares the
	// claims' names, as machines-api's apps do: at most one provider has
	// one, and it refuses an app name that starts with another's prefix or
	// is a provider's namespace.
	appNamespaces?: {
		label!:  #LabelKey
		prefix!: =~"^([a-z]([-a-z0-9]*[a-z0-9])?-)?$" & strings.MaxRunes(32)
	}

	// login is the provider's login client: the aud of the tokens it
	// accepts, which no other provider's client emits.
	login?: audience!: string & !=""

	// substrate is the identity the provider reaches Substrate's router
	// with, a SPIFFE ID, which the router's allowed list takes.
	substrate?: identity!: =~"^spiffe://[^ /]+(/[^ ]+)?$"
}
