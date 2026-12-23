// Package capabilities is the foundation as the holos.run website lists it.
// The website calls it Foundation, and keeps the word capability for what a
// platform team offers its projects (docs/capabilities/README.md). In this
// package a capability is a part of the foundation: what the distribution
// does for a platform, the distro components that deliver
// it, the upstream projects and the vendors who build it. pages, in
// pages.cue, is the front matter of each docs/capabilities/<slug>.md, which
// go generate ./... writes (cmd/capability-pages) and holos.run publishes at
// /foundation/<slug>/ under the docsite contract.
//
//	cd holos && cue vet -c ./capabilities
//	cd holos && cue export ./capabilities -e pages --out json
//
// cue vet -c fails when a vendor has no offer URL, when a component is not a
// component the registry knows, or when a capability that is not planned
// names no component.
package capabilities

import (
	"list"

	root "go.holos.run/distro/holos"
)

// #Verb is the verb a capability serves, after the Holos_Distro discussion:
// banks get new capabilities to secure, contain, control, monitor and evaluate
// the behavior of agentic AI platforms. A capability that fits no verb is in
// the platform group.
#Verb: "secure" | "contain" | "control" | "monitor" | "evaluate"

// #Group is where the landing page lists a capability: under its verb, or in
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

// #Project is an upstream open source project a capability is built from.
#Project: {
	name!: string
	url!:  #URL
	// note says how Holos carries the project when no component of its own
	// names it, such as agentgateway, bundled with istiod.
	note?: string
}

// #Vendor is a company that publicly sells a commercial layer on one of the
// capability's projects. Its name is plain text, never a logo, and url, the
// page of its public offer, is required, so the site never names a vendor
// without a source.
#Vendor: {
	name!: string
	// offer is the name of the commercial product, as the vendor's page
	// gives it.
	offer!: string
	// project is the name of the capability's project the offer is built on.
	project!: string
	url!:     #URL
}

// #Capability is one capability as written by hand.
#Capability: {
	slug!:  =~"^[a-z][a-z0-9-]*$"
	name!:  string
	group!: #Group
	// outcome is what the customer can now do, in one line.
	outcome!: string & =~"^[^\n]+$"
	// components are the distro components that deliver it. A capability
	// nothing serves yet names none and is planned.
	components: [...#Component] & list.UniqueItems()
	projects: [...#Project]
	vendors: [...#Vendor]
	// planned is true for a capability nothing serves yet, which may name no
	// component.
	planned: bool | *false
	if !planned {
		components: [_, ...]
	}

	let ProjectNames = [for P in projects {P.name}]
	vendors: [...{project: or(ProjectNames)}]
}
