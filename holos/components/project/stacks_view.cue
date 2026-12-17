package holos

// StacksView is the ClusterRole that lets a claim's owners and editors read
// the Holos API's Stacks (stacks.api.holos.run) in the claim's namespace
// with kubectl: get, list and watch, and nothing else. It aggregates into
// admin, edit and view, which a claim's owners and editors hold in its
// namespace (#ProjectRoleAccess, collections.cue), so it reaches no other
// namespace. A Stack changes only through the Holos API (HolosAPI.roles),
// whose writers' policy refuses anyone else, and a claim's viewers are bound
// to nothing in Kubernetes (#ProjectBoundRoles), so they read stacks through
// the API alone.
//
// It is the claims' right, not the Holos API server's, so it is in the
// distro, beside the other cluster-wide objects of the claims, which the
// app-definition component renders once for the cluster, and renders where
// the cluster serves Stacks (HolosAPI.stacks).
StacksView: name: "holos-api-stacks-view"

if ProjectName == "" && PlaceholderTag == "" && AppTag == "definition" if HolosAPI.stacks.enabled {
	_appDefinition: resources: ClusterRole: (StacksView.name): {
		metadata: labels: {
			"rbac.authorization.k8s.io/aggregate-to-view":  "true"
			"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
			"rbac.authorization.k8s.io/aggregate-to-admin": "true"
		}
		rules: [{
			apiGroups: [HolosAPI.group]
			resources: ["stacks"]
			verbs: ["get", "list", "watch"]
		}]
	}
}
