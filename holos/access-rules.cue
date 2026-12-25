@extern(embed)
package holos

// _AccessRules is what the capability access-rules is, on every cluster that offers
// it: Istio's own AuthorizationPolicy, which a project's owners write themselves
// (docs/upstream-kinds.md, docs/project-access.md). It has the words that people and
// Claude read, and the kind. A cluster adds who may use it
// (providers.holosAPI.capabilities, clusters.cue). What an owner may write in it is in
// components/ingress-gateway/access-rules.cue: change the instructions with it.
//
// It has no list and no form. The platform writes policies in each project too, and
// the console would show those as the project's.
_AccessRules: {
	displayName: "Access rules"
	description: "Say who may call your services: let an app of another project or a block of addresses in, or refuse a caller, with Istio's AuthorizationPolicy. A project's owners write them."
	category:    "network"

	instructions: _ @embed(file=access-rules/SKILL.md, type=text)

	resources: [{group: "security.istio.io", resource: "authorizationpolicies"}]
}
