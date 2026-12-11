package capabilities

import "list"

// capability is each capability as written in capabilities.cue, by slug.
capability: [SLUG=string]: #Capability & {slug: SLUG}

// order is the order capabilities.cue lists the capabilities in, which a
// struct does not keep through an export.
order: [...string]
order: list.UniqueItems()
_orderCovers: {for S, _ in capability {(S): list.Contains(order, S) & true}}
_orderKnown: {for S in order {(S): list.Contains([for K, _ in capability {K}], S) & true}}

// pages is the front matter of each capability's page, by slug, as the
// docsite contract asks for it. go generate ./... (cmd/capability-pages)
// writes it into docs/capabilities/<slug>.md above the page's prose. weight
// orders a capability within its group, 10, 20, 30, in the order
// capabilities.cue lists them.
let InGroup = {
	for S in order {
		(capability[S].group): [for T in order if capability[T].group == capability[S].group {T}]
	}
}
pages: {
	for G, L in InGroup for I, S in L {
		let C = capability[S]
		(S): {
			type:       "capabilities"
			title:      C.name
			group:      C.group
			weight:     (I + 1) * 10
			outcome:    C.outcome
			planned:    C.planned
			components: C.components
			projects:   C.projects
			vendors:    C.vendors
		}
	}
}
