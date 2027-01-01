// Package foundation is the foundation as the holos.run website lists it: what
// capabilities and controls stand on (docs/foundation/README.md). A part of it
// is something the distribution does for a platform, with the distro components
// that deliver it, and the upstream projects and the vendors who build it.
// It is no Capability, which a platform team offers its projects
// (providers.holosAPI.capabilities, clusters.cue).
//
// pages, in pages.cue, is the front matter of each docs/foundation/<slug>.md,
// which go generate ./... writes (cmd/foundation-pages) and holos.run publishes at
// /foundation/<slug>/ under the docsite contract.
//
//	cd holos && cue vet -c ./foundation
//	cd holos && cue export ./foundation -e pages --out json
//
// cue vet -c fails when a vendor has no offer URL, when a component is not a
// component the registry knows, or when a part that is not planned
// names no component.
package foundation

import (
	"list"

	root "go.holos.run/distro/holos"
)

// #Verb is the verb a part serves, after the Holos_Distro discussion:
// banks get new capabilities to secure, contain, control, monitor and evaluate
// the behavior of agentic AI platforms. A part that fits no verb is in
// the platform group.
#Verb: "secure" | "contain" | "control" | "monitor" | "evaluate"

// #Group is where the landing page lists a part: under its verb, or in
// the platform group. holos.run keeps the order and the titles of the groups.
#Group: #Verb | "platform"

// #URL is a public web address.
#URL: =~"^https://[^ ]+$"

// #Component is a component the registry knows: the directory under
// components/ that an entry of the registry renders from (#Registration.component,
// registry.cue), such as holos-authenticator, never the instance it renders
// as, such as seabank-authenticator. A helper that is no entry of its own,
// such as oauth2-proxy (components/oauth2-proxy.cue), or files bundled with
// another component, such as agentgateway with istiod, is not one.
#Component: or([for C in root.registry {C.component}])

// #Project is an upstream open source project a part is built from.
#Project: {
	name!: string
	url!:  #URL
	// note says how Holos carries the project when no component of its own
	// names it, such as agentgateway, bundled with istiod.
	note?: string
}

// #Vendor is a company that publicly sells a commercial layer on one of the
// part's projects. Its name is plain text, never a logo, and url, the
// page of its public offer, is required, so the site never names a vendor
// without a source.
#Vendor: {
	name!: string
	// offer is the name of the commercial product, as the vendor's page
	// gives it.
	offer!: string
	// project is the name of the part's project the offer is built on.
	project!: string
	url!:     #URL
}

// #Part is one part of the foundation as written by hand.
#Part: {
	slug!:  =~"^[a-z][a-z0-9-]*$"
	name!:  string
	group!: #Group
	// outcome is what the customer can now do, in one line.
	outcome!: string & =~"^[^\n]+$"
	// components are the distro components that deliver it. A part
	// nothing serves yet names none and is planned.
	components: [...#Component] & list.UniqueItems()
	projects: [...#Project]
	vendors: [...#Vendor]
	// planned is true for a part nothing serves yet, which may name no
	// component.
	planned: bool | *false
	if !planned {
		components: [_, ...]
	}

	let ProjectNames = [for P in projects {P.name}]
	vendors: [...{project: or(ProjectNames)}]
}
