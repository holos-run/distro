package apps

import "strings"

// #App is the app surface: what a provider gets for each app and what it
// reports back. The core is identity and result alone (interview Q6). Params,
// quota, machine sizes, sets, images and the namespace are the provider's.
#App: {
	// name is the app's name.
	name!: #DNSLabel
	// org and creator come from the verified token of the request that made
	// the app, never from params: no kind's parameter may take either name
	// (#Parameter), and a provider sets them from the token alone.
	org!: string & !=""
	// issuer is the iss of the verified token, where the provider keeps
	// it: a username is one person only within one issuer, and a creator
	// client's token can come from another cluster's realm.
	creator!: {
		username!: string & !=""
		email?:    string & =~"^[^@ ]+@[^@ ]+$"
		issuer?:   =~"^https://[^ ]+$"
	}
	// kind is the app's kind, and provider the kind's provider. An app's
	// provider follows from its kind, never from a label, so an app never
	// moves provider when a label changes (interview Q10b). #Check.#App
	// holds the two together.
	kind!:     #DNSLabel
	provider!: #Name

	// status is what the provider reports at runtime, for a runtime reader.
	// The render never knows it.
	status?: #AppStatus
}

// #AppStatus is the result of an app: its URLs and its ready condition.
#AppStatus: {
	urls?: [...=~"^https?://[^ ]+$"]
	// observedGeneration, where the provider has generations, is the
	// generation of the app's record the condition is about. Where the
	// record has generations, a reader takes a condition for another
	// generation, or with none, as not ready, as the distro's readyWhen does
	// for KRO's children.
	ready?: {
		status!:             "True" | "False" | "Unknown"
		observedGeneration?: int & >=0
		reason?:             =~"^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$" & strings.MaxRunes(1024)
		message?:            string & strings.MaxRunes(32768)
	}
}
