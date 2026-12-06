package capabilities

import "list"

// capability is each capability as written in capabilities.cue, by slug.
capability: [SLUG=string]: #Capability & {slug: SLUG}

// site is what hack/site.sh exports as site/data/capabilities.json: the
// groups in order, each with its capabilities in the order capabilities.cue
// writes them, and every capability by slug. It carries no status: the site
// says what each capability does, and its page lists the components that
// deliver it.
let Groups = groups
let Capabilities = capability
site: {
	groups: [for G in Groups {
		G & {capabilities: [for S in order if Capabilities[S].group == G.slug {S}]}
	}]
	capabilities: Capabilities
}

// order is the order capabilities.cue lists the capabilities in, which a
// struct does not keep through an export as the site reads it.
order: [...string]
order: list.UniqueItems()
_orderCovers: {for S, _ in capability {(S): list.Contains(order, S) & true}}
_orderKnown: {for S in order {(S): list.Contains([for K, _ in capability {K}], S) & true}}
