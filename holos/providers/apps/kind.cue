package apps

import "strings"

// #AppKind is the neutral core of a kind of app (interview Q7). The kind
// names its provider (interview Q10b), and holds the provider's own part
// under providers.<provider>, which the provider's #Kind closes: for
// machines-api, the machine sizes, records, quota, sets, registries,
// credentials and egress that its AppKind CRD carries beside the core.
// #Check holds provider to the cluster's providers, so a misspelled
// provider fails cue vet by name.
#AppKind: {
	name!:       #DNSLabel
	provider!:   #Name
	description: string & !="" & strings.MaxRunes(256)
	// default is the kind a request through the provider makes when it
	// names none. A provider has at most one (interview Q16, #Check).
	default: bool | *false
	// definition is what makes the kind's records, such as a KRO
	// ResourceGraphDefinition, by name.
	definition!: string & !=""
	// record is the kind's record type.
	record!: {
		apiVersion!: =~"^([a-z0-9]([-a-z0-9]*[a-z0-9])?[.])+[a-z]+/v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$"
		kind!:       =~"^[A-Z][A-Za-z0-9]*$"
		plural!:     =~"^[a-z][a-z0-9]*$"
	}
	// parameters are what a request may set on a record of the kind. Where
	// each goes in the record is the provider's.
	parameters: [...#Parameter]
	// creators are the named platform clients that create the kind's
	// records in place of people. Empty, people create them.
	creators: [...string & !=""]
	// labels are the kind's capability labels and its provider label, which
	// the provider renders on the kind's object (interview Q10c).
	labels: #Labels & {(#ProviderLabel): provider}

	// providers holds the provider's part, closed by its #Kind (#Check). A
	// kind of a provider with no #Kind holds an empty struct, which is
	// concrete where _ would not be.
	providers: {(provider): {...}}
}

// #Parameter is a parameter a request may set on a record. Its name is never
// one the app surface sets, so a request cannot set the creator or the org
// (#App).
#Parameter: {
	name!:        =~"^[a-z][a-zA-Z0-9]*$" & !="name" & !="org" & !="creator" & !="kind" & !="provider"
	type!:        "string" | "integer" | "boolean"
	description!: string & !=""
	default?:     string
	required:     bool | *false
	enum?: [...string]
}
