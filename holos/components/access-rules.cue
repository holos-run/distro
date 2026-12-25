package holos

// AccessRules is the capability access-rules: a project's owners write Istio's own
// AuthorizationPolicy in its namespace, to let in an app of another project or a
// block of addresses, or to refuse a caller (docs/project-access.md,
// docs/upstream-kinds.md). Every component's package has this file, so it holds
// only what more than one of them reads. The rules of what an owner may write, and
// the guard of the platform's own policies, are beside those of the program that
// makes a project's waypoint (components/ingress-gateway/access-rules.cue). What the
// capability is, for people and for Claude, is access-rules.cue of the module's root
// with its SKILL.md.
AccessRules: {
	// enabled is where the cluster offers the capability. Without the offer the kind
	// has no rules, so no project may write it, from Git neither (#ProjectKinds,
	// manifests.cue).
	enabled: Cluster.providers.holosAPI.capabilities[capability] != _|_

	capability: "access-rules"
	group:      "security.istio.io"
	resource:   "authorizationpolicies"

	// editRole is the ClusterRole of the kind for a project's owners. Its editors do
	// not have it.
	editRole: "capability-\(capability)-edit"

	// guard is the admission policy that keeps the platform's own policies in a
	// project the platform's.
	guard: "platform-access-rules"

	// names are the policies that the platform writes in a project, which no project
	// may write. One that ends with a star stands for each name that begins with the
	// rest of it: capabilities-access writes those (Capabilities.access).
	names: [ProjectCallers.others.name, "platform-*", ClaimRoute.proxy.name, ClaimRoute.upstreamPolicy]
}

// It is a contract kind (Contracts, components/console-project-root.cue): in a
// project of the console its owners alone write it, also from a repository of
// theirs. Argo CD may, since the rules of the kind hold it as they hold a person, and only
// an owner writes the Application that it syncs.
if AccessRules.enabled {
	Contracts: AuthorizationPolicy: {
		group:     AccessRules.group
		resource:  AccessRules.resource
		adminRole: AccessRules.editRole
		git:       true
		platforms: true
	}
}
