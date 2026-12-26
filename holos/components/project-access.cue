package holos

import "list"

// Capabilities.access is the program capabilities-access of
// holos-run/capabilities. It turns the lists of a cluster (projectAccess,
// clusters.cue) into policies of the mesh: who may call each project's services,
// and from which addresses its names can be reached (docs/project-access.md). Where a
// rule has to read a request, it makes a waypoint in the project.
//
//   - namespace is its own, which no project may take (Projects.reserved). Nobody
//     reaches the program there: it serves its health and its metrics.
//   - settings is the file that it reads on each look, so a change of the lists
//     needs no restart.
//   - approvedAnnotation is on a project's Namespace, and has the apps and the blocks
//     of addresses that its owners let in, in the console
//     (ProjectRoot.approvedAccess). The program writes the policy of each that the
//     lists of the cluster do not deny, and says in accessStateAnnotation what came of
//     each.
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

		approvedAnnotation:    "holos.run/approved-access"
		accessStateAnnotation: "holos.run/access-state"

		// signIn are the Services of each claim with a route that only the sign-in proxy
		// and the ingress Gateway lead to, by claim. No owner opens one to another
		// project (components/ingress-gateway/access-rules.cue).
		signIn: {
			for C, P in clusterProjects[Cluster.name] if P.route != _|_ {
				(C): [ClaimRoute.proxy.name, P.route.service]
			}
		}

		let Lists = Cluster.projectAccess
		let SignIn = signIn
		settings: {
			callers:   Lists.callers
			addresses: Lists.addresses
			projects: {for P, L in Lists.projects {(P): {
				callers:   L.callers
				addresses: L.addresses
			}}}
			// approvals are the limits of what an owner lets in, which are those of the
			// policies that owners write.
			approvals: {
				widest: Lists.widest
				projects: {for P, L in Lists.projects if L.widest != _|_ {(P): L.widest}}
				"signIn": SignIn
			}
			gateway: {
				namespace:      IngressGateway.namespace
				"name":         IngressGateway.name
				serviceAccount: IngressGateway.serviceAccount
				"zones":        zones
			}
			trustDomain: Istio.trustDomain
			"waypoint": {
				"name": waypoint.name
				accessLogging: (RequestLog.#WaypointLogging & {gateway: "\(Istio.trustDomain)/ns/\(IngressGateway.namespace)/sa/\(IngressGateway.serviceAccount)"}).out
			}
		}

		// waypoint is the proxy that the program makes in a project where a rule needs
		// to read a request: an allowed caller of a Service that speaks HTTP, or a policy
		// of the project's owner (docs/project-access.md). It is Istio's own, on Envoy.
		//
		//   - managedBy marks what is the waypoint's, and stateAnnotation is on the
		//     project's Namespace and says how the waypoint is.
		//   - replicas and resources are its pods', which istiod makes from the defaults
		//     of the class (components/istiod).
		//   - room is what two pods of it ask for, on top of each project's quota, so that
		//     the platform's proxy takes nothing of what the project may use
		//     (components/restore-room.cue). roomAnnotation is on the quota and says it.
		//     It is there before a waypoint is, since what makes the quota does not know
		//     which project has one.
		waypoint: {
			"enabled":       enabled
			"name":          "waypoint"
			managedBy:       "\(NAME)-waypoint"
			stateAnnotation: "holos.run/waypoint"
			roomAnnotation:  "holos.run/waypoint-room"
			replicas:        Cluster.sizing.waypoint.replicas
			resources: {
				requests: {cpu: "100m", memory: "128Mi"}
				limits: {cpu: "2", memory: Cluster.sizing.waypoint.memoryLimit}
			}
			room: {}
			// roomSays is what the quota's description adds.
			roomSays: [if enabled {" They also have room for the project's waypoint, a proxy that the platform makes where a rule about callers or addresses needs one (\(roomAnnotation))."}, ""][0]
			if enabled {
				let Two = {
					of:  string
					one: string
					out: (#QuotaCanonical & {figure: of, in: 2 * (#QuotaQuantity & {figure: of, in: one}).out}).out
				}
				room: {
					"requests.cpu": (Two & {of: "requests.cpu", one: resources.requests.cpu}).out
					"requests.memory": (Two & {of: "requests.memory", one: resources.requests.memory}).out
					"limits.memory": (Two & {of: "limits.memory", one: resources.limits.memory}).out
					pods: 2
				}
			}
		}

		let NAME = name
		let NAMESPACE = namespace
		resources: {
			let RBAC = "rbac.authorization.k8s.io"
			let Subjects = [{kind: "ServiceAccount", "name": NAME, "namespace": NAMESPACE}]

			// RBAC cannot hold a write to a name, to a kind of rule or to a label. The
			// guard does.
			ClusterRole: (NAME): rules: [
				{apiGroups: [""], "resources": ["namespaces"], verbs: ["get", "list", "watch", "patch"]},
				{apiGroups: [""], "resources": ["services"], verbs: ["get", "list", "patch"]},
				{apiGroups: [""], "resources": ["pods"], verbs: ["list"]},
				{apiGroups: ["discovery.k8s.io"], "resources": ["endpointslices"], verbs: ["list"]},
				{apiGroups: ["security.istio.io"], "resources": ["authorizationpolicies"], verbs: ["get", "list", "watch", "create", "update", "delete"]},
				{apiGroups: ["gateway.networking.k8s.io"], "resources": ["gateways"], verbs: ["get", "list", "create", "update", "delete"]},
				{apiGroups: ["telemetry.istio.io"], "resources": ["telemetries"], verbs: ["get", "create", "update", "delete"]},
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
// An owner can let a block in on every cluster that runs the program.
let Blocks = list.FlattenN([for L in [Cluster.projectAccess, for P in Cluster.projectAccess.projects {P}] {[L.addresses.allow, L.addresses.deny]}], -1)
if len(Blocks) > 0 || Capabilities.access.enabled {
	IngressGateway: addressRules: true
}
