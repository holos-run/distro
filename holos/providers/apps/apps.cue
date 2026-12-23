// Package apps is the interface between the distro and a deployment
// provider, the code that deploys apps (the Deployment_Provider_Interface
// planning project). The root package imports it in
// components/providers.cue, which declares holos-api as the one provider,
// the closed #HolosAPI that embeds #Provider (components/holos-api.cue), and
// holds the cluster's providers to #Check. The platform reads each enabled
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
// TestProviderInterface (holos/rendertest) vets toy providers against it, and
// shows what it refuses.
package apps

import "strings"

// #Name is a provider's name, its key in the cluster's providers, such as
// holosAPI.
#Name: =~"^[a-z][a-zA-Z0-9]*$" & strings.MaxRunes(63)

// #DNSLabel is one label of a DNS name, which is also a namespace's name.
#DNSLabel: =~"^[a-z]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)

// #LabelKey is a Kubernetes label key with a domain prefix, such as
// capability.holos.run/sets. The prefix is required: whoever defines a key
// owns its domain, so two owners never take one key (interview Q10a).
#LabelKey: =~"^([a-z0-9]([-a-z0-9]*[a-z0-9])?[.])+[a-z]([-a-z0-9]*[a-z0-9])?/[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$" & strings.MaxRunes(317)

// #LabelValue is a Kubernetes label value.
#LabelValue: =~"^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$" & strings.MaxRunes(63)

// #Labels are the labels of a provider. A capability is a label whose key
// says what is supported, such as capability.holos.run/sets: "true". There is
// no list of known keys: a provider says what it supports (interview Q10,
// Q10a).
#Labels: [#LabelKey]: #LabelValue

// #Provider is the core every provider gets. A provider owns a closed
// definition that embeds it and adds its own fields, so a misspelled key in
// the provider's struct fails cue vet:
//
//	#Toy: {apps.#Provider, replicas: int}
#Provider: {
	name!:    #Name
	labels:   #Labels
	platform: #Platform
}

// #Providers are the providers a cluster enables, keyed by name. Each value
// is the provider's own closed definition: the root package unifies each key
// with its provider's, such as holosAPI with #HolosAPI, and this holds only
// the core to the shape every provider shares.
#Providers: [NAME=string]: {#Provider, ...} & {name: NAME}
