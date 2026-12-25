package holos

import "list"

// Capabilities.hosts is the program capabilities-hosts of holos-run/capabilities.
// It opens, on the network, the hosts outside the cluster that each project may
// use, and lists the hosts that its pods call (docs/outside-hosts.md, The pods
// themselves).
//
//   - namespace is its own, which no project may take (Projects.reserved). Nobody
//     reaches the program there: it serves its health and its metrics.
//   - settings is the file that it reads, on each look, so a change of the lists
//     needs no restart. It is the lists of OutsideHosts, so the network and the
//     admission policy agree on each host.
//   - resources are its rights. The site's own component capabilities renders them
//     beside the program (docs/sites.md). An admission rule holds this one user to
//     what RBAC cannot say (components/outside-hosts/network.cue).
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	hosts: {
		enabled: [if Enabled {Cluster.pins.capabilities.hosts != _|_}, false][0]

		name:      "capabilities-hosts"
		namespace: name
		user:      "system:serviceaccount:\(namespace):\(name)"
		// labels are its pods'.
		labels: app: name

		if enabled {
			let H = Cluster.pins.capabilities.hosts
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.hosts):\(H.version)@\(H.digest)"
		}

		let N = OutsideHosts.network
		settings: {
			let L = OutsideHosts.lists
			allow: L.allow
			deny: list.Concat([ModelProviderHosts, L.deny])
			projects:    L.projects
			inCluster:   OutsideHosts.owners.names
			kinds:       OutsideHosts.owners.kinds
			watched:     N.watched
			ownPolicies: N.ownPolicies
			networks: [Cluster.network.podSubnet, Cluster.network.serviceSubnet]
			if N.gateway.enabled {
				gateway: {
					namespace: N.gateway.namespace
					"labels":  N.gateway.labels
					watched:   N.gateway.watched
				}
			}
		}

		let NAME = name
		let NAMESPACE = namespace
		let OBJECT = N.name
		resources: {
			let RBAC = "rbac.authorization.k8s.io"
			let Subjects = [{kind: "ServiceAccount", "name": NAME, "namespace": NAMESPACE}]

			// RBAC cannot hold a create to a name. The guard does.
			ClusterRole: (NAME): rules: [
				{apiGroups: [""], "resources": ["namespaces"], verbs: ["get", "list", "watch"]},
				{apiGroups: ["networking.k8s.io"], "resources": ["networkpolicies"], verbs: ["list"]},
				{apiGroups: ["cilium.io"], "resources": ["ciliumnetworkpolicies"], verbs: ["create"]},
				{apiGroups: ["cilium.io"], "resources": ["ciliumnetworkpolicies"], resourceNames: [OBJECT], verbs: ["get", "update", "delete"]},
				{apiGroups: [""], "resources": ["configmaps"], verbs: ["create"]},
				{apiGroups: [""], "resources": ["configmaps"], resourceNames: [OBJECT], verbs: ["get", "update"]},
			]
			ClusterRoleBinding: (NAME): {
				roleRef: {apiGroup: RBAC, kind: "ClusterRole", "name": NAME}
				subjects: Subjects
			}
			Role: (NAME): {
				metadata: "namespace": NAMESPACE
				rules: [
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

// OutsideHosts.network holds the pods of the projects, and Substrate's egress
// gateway, to the hosts outside the cluster that they may use, on a cluster that
// runs capabilities-hosts (docs/outside-hosts.md, The pods themselves).
//
//   - Its policies are in components/outside-hosts/network.cue. They close, and come
//     from Git, so a new project is closed from its first moment, and stays so while
//     the program is down. The program opens: it writes a CiliumNetworkPolicy named
//     name in each project, and one beside the gateway.
//   - Closed is a way out of the cluster, to an address or a name. Everything in the
//     cluster stays open here: its DNS, the model gateway, Temporal, the stores and
//     the collector. The mesh holds one project's pods from another's
//     (ProjectCallers).
//   - watched are the projects that nothing holds yet. Their lookups go through the
//     DNS proxy of Cilium, so the flow log has the names that they call.
//   - ownPolicies are labels of pods for which only the NetworkPolicies of their
//     namespace open a way, in the cluster too: Substrate's workers, the workspaces
//     of Coder, and a project's own pods that ask for it. What one policy opens, no
//     other can close, so opening the cluster to those pods would undo what their
//     NetworkPolicy says. A pod that wears a label without such a policy reaches
//     nothing, so the label is no way round the hold.
//   - gateway is Substrate's egress gateway, which calls the hosts for the actors.
//     Its own policies hold each actor. This holds the gateway to the hosts of all
//     projects together.
//   - relay is Hubble's, which has the flow log of every node (components/cilium). It
//     asks for no login, so a policy lets the program alone in.
OutsideHosts: network: {
	enabled: Capabilities.hosts.enabled
	name:    OutsideHosts.name
	label:   "holos.run/project"

	watched: OutsideHosts.lists.watched
	ownPolicies: [
		"ate.dev/worker-pool",
		"holos.run/network-policies-only",
		"workspaces.holos.run/workspace",
	]
	gateway: {
		enabled:   Takes.substrate
		namespace: Substrate.namespace
		labels: app: "atenet-egress"
		watched: OutsideHosts.lists.watchedGateway
	}
	relay: {
		name:      "hubble-relay"
		namespace: "kube-system"
		port:      4245
		address:   "\(name).\(namespace).svc.\(Cluster.network.dnsDomain):80"
	}
}
