package foundation

import "list"

// part is each part of the foundation as written in foundation.cue, by slug.
part: [SLUG=string]: #Part & {slug: SLUG}

// order is the order foundation.cue lists the parts in, which a
// struct does not keep through an export.
order: [...string]
order: list.UniqueItems()
_orderCovers: {for S, _ in part {(S): list.Contains(order, S) & true}}
_orderKnown: {for S in order {(S): list.Contains([for K, _ in part {K}], S) & true}}

// pages is the front matter of each part's page, by slug, as the
// docsite contract asks for it. go generate ./... (cmd/foundation-pages)
// writes it into docs/foundation/<slug>.md above the page's prose. weight
// orders a part within its group, 10, 20, 30, in the order foundation.cue
// lists them.
let InGroup = {
	for S in order {
		(part[S].group): [for T in order if part[T].group == part[S].group {T}]
	}
}
pages: {
	for G, L in InGroup for I, S in L {
		let P = part[S]
		(S): {
			type:       "foundation"
			title:      P.name
			group:      P.group
			weight:     (I + 1) * 10
			outcome:    P.outcome
			planned:    P.planned
			components: P.components
			projects:   P.projects
			vendors:    P.vendors
		}
	}
}
