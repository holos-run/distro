// Package apps is the interface between the distro and a deployment
// provider, the code that deploys apps (the Deployment_Provider_Interface
// planning project). The root package imports it in
// components/providers.cue, which declares machines-api as the one provider,
// the closed #MachinesAPI that embeds #Provider (components/machines-api.cue),
// and holds the cluster's providers and their app kinds (AppKinds,
// components/app-kinds.cue) to #Check. The platform reads each enabled
// provider's #Platform where it serves every provider: the ingress Gateway's
// listener for each zone, the private CA's wildcard for it, the Substrate
// router's allowed list and KRO's write guard; and every defined provider's
// zone label and namespace among the reserved claim names.
//
// It holds definitions only, and never imports the root package, so the root
// package can import it. It has a small core every provider gets and a
// struct each provider owns, keyed by the provider's name (interview Q4).
// Nothing inherits from anything: the core says only what every provider can
// keep, Heroku included.
//
//	cd holos && cue vet ./providers/apps
//
// TestProviderInterface (holos/rendertest) vets a toy provider and toy kinds
// against it, and shows what it refuses.
package apps

import "strings"

// #Name is a provider's name, its key in the cluster's providers, such as
// machinesAPI. It is a label value too, under #ProviderLabel.
#Name: =~"^[a-z][a-zA-Z0-9]*$" & strings.MaxRunes(63)

// #DNSLabel is one label of a DNS name, which is also a namespace's name.
#DNSLabel: =~"^[a-z]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)

// #LabelKey is a Kubernetes label key with a domain prefix, such as
// capability.holos.run/sets. The prefix is required: whoever defines a key
// owns its domain, so two owners never take one key (interview Q10a).
#LabelKey: =~"^([a-z0-9]([-a-z0-9]*[a-z0-9])?[.])+[a-z]([-a-z0-9]*[a-z0-9])?/[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$" & strings.MaxRunes(317)

// #LabelValue is a Kubernetes label value.
#LabelValue: =~"^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$" & strings.MaxRunes(63)

// #Labels are the labels of a provider or an app kind. A capability is a
// label whose key says what is supported, such as
// capability.holos.run/sets: "true". A selector matches it on the key
// existing (#Select). There is no list of known keys: a provider or a kind
// says what it supports, and a consumer selects on the keys it needs
// (interview Q10, Q10a).
#Labels: [#LabelKey]: #LabelValue

// #ProviderLabel names the provider on every object rendered for one of its
// app kinds, since the AppKind CRD has no field for it (interview Q10c).
#ProviderLabel: "provider.holos.run/name"

// #Provider is the core every provider gets. A provider owns a closed
// definition that embeds it and adds its own fields, so a misspelled key in
// the provider's struct fails cue vet:
//
//	#Toy: {apps.#Provider, replicas: int, #Kind: {size: int}}
//
// #Kind, where a provider defines it, is the provider's part of each of its
// app kinds, which the kind holds under providers.<name> (#AppKind,
// interview Q7). It is the provider's, not the core's: #Provider declares no
// #Kind, since a #Kind of _ or {...} here would open every provider's own,
// and a misspelled key in a kind's part would pass. A provider that defines
// none takes no part: its kinds' part is a closed empty struct (#Check).
//
// #AppName holds the names of the provider's apps. It is #DNSLabel unless
// the provider narrows it, as Heroku does to leave room for its own prefix
// in a Heroku app name of 30 characters. #Check.#App unifies it with an
// app's name. Unlike #Kind, #Provider declares it: a narrower string opens
// nothing. cue does not close a struct's definitions, so a misspelled one,
// such as #AppNam, is a new definition that vets and narrows nothing; a
// provider's own test of a name it refuses is the check.
#Provider: {
	#AppName: #DNSLabel
	name!:    #Name
	labels:   #Labels
	platform: #Platform
}

// #Providers are the providers a cluster enables, keyed by name. Each value
// is the provider's own closed definition: the root package unifies each key
// with its provider's, such as machinesAPI with #MachinesAPI, and this holds
// only the core to the shape every provider shares.
#Providers: [NAME=string]: {#Provider, ...} & {name: NAME}

// #Select names the members of from whose labels hold every key in keys,
// matched on the key existing, never on its value. from is the providers or
// the app kinds of a cluster. Selection across providers works in CUE at
// render time; at runtime a reader lists each provider's app kind type.
#Select: {
	from: [string]: {labels: #Labels, ...}
	keys: [...#LabelKey]
	out: [for N, V in from if len([for K in keys if V.labels[K] == _|_ {K}]) == 0 {N}]
}
