package holos

import "list"

// ProjectCallers are who may call a project's pods (the Project_Claim_Waypoints
// planning project, section 2): the project itself, by one policy that refuses
// everybody else (others), and the platform's services that call into projects,
// each let in by name. Istio's ALLOW policies add up, so each of these adds one
// caller to one kind of server and changes nothing else.
//
//   - operator is CloudNativePG's, which reads the status of each PostgreSQL
//     instance and never calls a database Ready without it. Its pod alone is in
//     the mesh (components/cloudnative-pg), so a policy can name it.
//   - egress is Substrate's egress gateway, which carries the apps of every
//     project on Agent Substrate. It is let in at the servers that expect it, on
//     their data port, and never at a whole project: to the mesh its callers are
//     one, and Substrate's own egress policy is what holds one project's apps off
//     another's server. It is in the mesh where projects may run workloads (Capabilities,
//     components/substrate), and is no caller elsewhere.
//
//   - metrics is the Prometheus of the projects (Monitoring.projects), which
//     scrapes the pods that a project's own monitors select, on any port, since
//     the project says which. A monitor reaches no other project's pods.
//   - alerts is the Alertmanager of the projects (Monitoring.projects.alerts), on a
//     cluster that lists a Service of a project as a place for alerts. The
//     network lets it connect to the pods of the listed Services and to no others.
//
// The ingress gateway is let in at a claim's sign-in proxy (ClaimRoute,
// components/project.cue). The platform's own Prometheus reads no project. A service
// added later that calls into projects joins the mesh with its pod alone and gets
// a rule here, or beside the server that expects it.
//
// The apps of other projects are not here: the cluster's lists name those
// (projectAccess, clusters.cue; docs/project-access.md).
ProjectCallers: {
	operator: {
		namespace: "cnpg-system"
		// serviceAccount is the chart's.
		serviceAccount: "cloudnative-pg"
		principal:      "\(Istio.trustDomain)/ns/\(namespace)/sa/\(serviceAccount)"
		// port is each instance's status port.
		port: 8000
	}
	egress: {
		enabled:   Capabilities.controller.enabled
		principal: "\(Istio.trustDomain)/ns/\(Substrate.namespace)/sa/atenet-egress"
	}

	metrics: {
		enabled:   Monitoring.projects.enabled
		principal: Monitoring.projects.principal
	}

	alerts: {
		enabled:   Monitoring.projects.enabled && len(Monitoring.projects.alerts.inside) > 0
		principal: Monitoring.projects.alerts.principal
	}

	// others is the one policy that closes a project to every other namespace: an
	// ALLOW with no selector that names the namespace itself, and metrics and alerts
	// where the cluster has them, so Istio refuses each caller that no other ALLOW on the pod names. ztunnel enforces it in
	// front of the pod. A caller outside the mesh has no identity and is refused
	// too; the kubelet's probes are not. Each project's namespace has it from the
	// start: a claim's from components/project, a console project's from its
	// ProjectRoot. No owner can change it: the
	// admission policy AccessRules.guard keeps it the platform's where owners write
	// Istio's AuthorizationPolicy, and elsewhere no project role holds the kind. The
	// admission policy project-pods-stay-in-the-mesh (components/istio-cni)
	// refuses the pods it would not hold. An ALLOW of an owner's is at the waypoint and
	// never at a pod (components/ingress-gateway/access-rules.cue).
	//
	// watched is whether the project PROJECT is not closed yet, on a cluster that
	// lists it (#Cluster.watchedProjects).
	others: {
		name: "refuse-other-projects"
		#Spec: {
			namespace: string
			let Namespace = namespace
			out: {
				action: "ALLOW"
				rules: [
					{from: [{source: namespaces: [Namespace]}]},
					if metrics.enabled {from: [{source: principals: [metrics.principal]}]},
					if alerts.enabled {from: [{source: principals: [alerts.principal]}]},
				]
			}
		}
		#Watched: {
			project: string
			out:     list.Contains(Cluster.watchedProjects, project)
		}
	}

	// #Server is the policy's spec for the pods that selector picks in namespace: the
	// namespace itself on every port, the egress gateway on port alone, and
	// what rules adds. The namespace is named since an ALLOW that selects a pod
	// refuses every caller that no ALLOW on the pod names, so the policy means the
	// same with and without the project's own.
	#Server: {
		namespace: string
		selector: [string]: string
		port: int
		rules: [...]
		let Namespace = namespace
		let Selector = selector
		let Port = port
		let Rules = rules
		out: {
			selector: matchLabels: Selector
			action: "ALLOW"
			"rules": [
				{from: [{source: namespaces: [Namespace]}]},
				if egress.enabled {
					from: [{source: principals: [egress.principal]}]
					to: [{operation: ports: ["\(Port)"]}]
				},
				for R in Rules {R},
			]
		}
	}

	// databases is the one policy of a project's PostgreSQL instances, which each
	// project's namespace has from the start: a claim's from components/project,
	// a console project's from its ProjectRoot. It selects them by the label that
	// CloudNativePG puts on every instance's pod, so it holds for a Cluster
	// whoever wrote it: the project, a Database or the Holos API.
	databases: {
		name: "platform-callers-databases"
		#Spec: {
			namespace: string
			let Namespace = namespace
			out: (#Server & {
				"namespace": Namespace
				selector: "cnpg.io/podRole": "instance"
				port: 5432
				rules: [{
					from: [{source: principals: [operator.principal]}]
					to: [{operation: ports: ["\(operator.port)"]}]
				}]
			}).out
		}
	}
}
