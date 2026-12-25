package holos

import "list"

// Capabilities.access is the program capabilities-access of
// holos-run/capabilities. It turns the lists of a cluster (projectAccess,
// clusters.cue) into policies of the mesh: who may call each project's services,
// and from which addresses its names can be reached (docs/project-access.md).
//
//   - namespace is its own, which no project may take (Projects.reserved). Nobody
//     reaches the program there: it serves its health and its metrics.
//   - settings is the file that it reads on each look, so a change of the lists
//     needs no restart.
//   - resources are its rights. The site's own component capabilities renders them
//     beside the program (docs/sites.md). An admission rule holds this one user to
//     what RBAC cannot say (components/ingress-gateway/project-access.cue).
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	access: {
		enabled: [if Enabled {Cluster.pins.capabilities.access != _|_}, false][0]

		name:      "capabilities-access"
		namespace: name
		user:      "system:serviceaccount:\(namespace):\(name)"
		// labels are its pods'.
		labels: app: name

		if enabled {
			let A = Cluster.pins.capabilities.access
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.access):\(A.version)@\(A.digest)"
		}

		// zones are those in which each project has a part of its own,
		// *.<project>.<zone>.
		zones: [
			IngressGateway.domain,
			if HolosAPI.staticSites.installed {HolosAPI.staticSites.zone.domain},
			if Capabilities.urls.enabled {Capabilities.urls.zone.domain},
			if Takes["substrate-shim"] {AteGateway.domain},
		]

		let Lists = Cluster.projectAccess
		settings: {
			callers:   Lists.callers
			addresses: Lists.addresses
			projects: {for P, L in Lists.projects {(P): {
				callers:   L.callers
				addresses: L.addresses
			}}}
			gateway: {
				namespace: IngressGateway.namespace
				"name":    IngressGateway.name
				"zones":   zones
			}
			trustDomain: Istio.trustDomain
			// waypoint is the name of a project's waypoint, in a project that has one.
			waypoint: "waypoint"
		}

		let NAME = name
		let NAMESPACE = namespace
		resources: {
			let RBAC = "rbac.authorization.k8s.io"
			let Subjects = [{kind: "ServiceAccount", "name": NAME, "namespace": NAMESPACE}]

			// RBAC cannot hold a write to a name or to a kind of rule. The guard does.
			ClusterRole: (NAME): rules: [
				{apiGroups: [""], "resources": ["namespaces"], verbs: ["get", "list", "watch"]},
				{apiGroups: [""], "resources": ["services"], verbs: ["get"]},
				{apiGroups: ["discovery.k8s.io"], "resources": ["endpointslices"], verbs: ["list"]},
				{apiGroups: ["security.istio.io"], "resources": ["authorizationpolicies"], verbs: ["get", "list", "create", "update", "delete"]},
			]
			ClusterRoleBinding: (NAME): {
				roleRef: {apiGroup: RBAC, kind: "ClusterRole", "name": NAME}
				subjects: Subjects
			}
			Role: (NAME): {
				metadata: "namespace": NAMESPACE
				rules: [
					// A person makes it to stop the program (docs/project-access.md).
					{apiGroups: [""], "resources": ["configmaps"], resourceNames: ["stop"], verbs: ["get"]},
					{apiGroups: ["coordination.k8s.io"], "resources": ["leases"], verbs: ["get", "create", "update"]},
					{apiGroups: ["", "events.k8s.io"], "resources": ["events"], verbs: ["create", "patch"]},
				]
			}
			RoleBinding: (NAME): {
				metadata: "namespace": NAMESPACE
				roleRef: {apiGroup: RBAC, kind: "Role", "name": NAME}
				subjects: Subjects
			}
		}
	}
}

// A block of addresses is a rule at the Gateway on the address of the client, so
// the Gateway has to see that address and not a node's.
let Blocks = list.FlattenN([for L in [Cluster.projectAccess, for P in Cluster.projectAccess.projects {P}] {[L.addresses.allow, L.addresses.deny]}], -1)
if len(Blocks) > 0 {
	IngressGateway: addressRules: true
}
