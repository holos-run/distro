package holos

// Capabilities.temporal is the program capabilities-temporal of
// holos-run/capabilities, which makes the Temporal namespace that a project asks
// for with a TemporalNamespace (the Temporal_And_Events planning project,
// docs/project-capabilities.md). It is on where the cluster names temporal as the
// provider of the capability temporal.
//
//   - It makes the namespaces on the test instance alone (Temporals.test). Neither
//     a project nor its object says which server it is.
//   - It calls the internal frontend, which asks for no token and lets every caller
//     do everything. So the program is one apart, in a namespace of its own that no
//     project may take (Projects.reserved) and that nobody reaches, and the mesh lets
//     it alone in there beside the server's own (components/temporal).
//   - role is what it may do in a project: the login of the project's workers, the
//     Connection of Temporal's worker controller, and the roles of the project's
//     people on their Temporal namespace. The kit of the capability gives it that
//     role in each project that turned the capability on, and in no other
//     (Capabilities.projects). The kit also lets the project's GroupAttributes name
//     the realm. Both stay, when the project goes, until the last
//     TemporalNamespace and the last GroupAttribute are gone.
//   - settings is the file that the program reads.
//   - workers is a second program, capabilities-temporal-workers, which makes the
//     pods of each project's WorkerDeployment, a kind of Temporal's own. It is
//     Temporal's worker controller, run once for each project on list, which the kit
//     writes. Nobody reaches it, and the server knows it by each project's own token.
//     It stays, with the rights in the project, until the last WorkerDeployment
//     and the last Connection are gone, since both have its finalizer.
//   - serviceAccount and connection are what the first program makes in a project
//     for its workers (internal/temporalnamespace of holos-run/capabilities).
//   - What a project may write in a WorkerDeployment is in
//     components/temporal-worker-controller/projects.cue, and not here: every
//     component evaluates this file.
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	temporal: {
		enabled: [if Enabled if Cluster.capabilities.offered.temporal != _|_ {Cluster.capabilities.offered.temporal.provider == "temporal"}, false][0]

		capability: "temporal"

		name:      "capabilities-temporal"
		namespace: name
		// principal is how the mesh knows it.
		principal: "\(Istio.trustDomain)/ns/\(namespace)/sa/\(name)"
		role:      "\(name)-project"

		serviceAccount: "temporal-worker"
		connection:     "temporal"

		workers: {
			name:      "capabilities-temporal-workers"
			namespace: name
			role:      "\(name)-project"
			// list is the ConfigMap of the projects, in the program's namespace.
			list: {
				name:  "temporal-projects"
				key:   "projects.json"
				field: "projects"
			}
			kind: {group: TemporalWorkerController.group, resource: "workerdeployments"}
			if enabled {
				let P = Cluster.pins.capabilities.temporalWorkers
				image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.temporalWorkers):\(P.version)@\(P.digest)"
			}
		}

		// ca is where the program finds the private root, which is in a ConfigMap
		// of every namespace.
		ca: {
			configMap: PrivateCA.bundle
			key:       PrivateCA.bundleKey
			dir:       "/var/run/capabilities/private-ca"
		}

		if enabled {
			let P = Cluster.pins.capabilities.temporal
			let T = Temporals.test
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.temporal):\(P.version)@\(P.digest)"

			settings: {
				frontend: T.internalFrontend.address
				// The whole name: an app on Agent Substrate does not find a shorter one.
				host:     "\(T.frontend.service).\(T.namespace).svc.\(Cluster.network.dnsDomain)"
				port:     T.frontend.port
				address:  "\(T.frontend.host):443"
				caFile:   "\(ca.dir)/\(ca.key)"
				url:      T.web.url
				audience: T.authorization.audience
				roles: {
					instance:  PlatformController.instance
					attribute: T.authorization.attribute
					// Not admin, which could delete the namespace past the program.
					members: {owner: "write", editor: "write", viewer: "read"}
				}
			}
		}
	}

	// handover are the kinds that others wrote and that a capability of
	// holos-run/capabilities holds beside its own, by the capability's ID. The
	// site's component capabilities adds them to the rule of who may use the
	// capability, and to the Capability with the columns of their list. The rules
	// of what a project may write in each are with the component that installs it.
	handover: [ID=string]: [...{
		group:    string
		resource: string
		columns: [_, ...]
	}]
}

if Capabilities.temporal.enabled {
	Capabilities: handover: (Capabilities.temporal.capability): [{
		Capabilities.temporal.workers.kind
		columns: [
			{label: "Name", path: "metadata.name", format: "Text"},
			{label: "Version", path: "status.currentVersion.buildID", format: "Text"},
			{label: "Created", path: "metadata.creationTimestamp", format: "Time"},
		]
	}]

	Capabilities: projects: kits: temporal: {
		let P = Capabilities.temporal
		let Project = "$(project)"
		let Keycloaks = "keycloak.holos.run"
		objects: [{
			resource: "rolebindings"
			object: {
				metadata: name: P.name
				roleRef: name:  P.role
				subjects: [{name: P.name, namespace: P.namespace}]
			}
		}, {
			resource: "rolebindings"
			object: {
				metadata: name: P.workers.name
				roleRef: name:  P.workers.role
				subjects: [{name: P.workers.name, namespace: P.workers.namespace}]
			}
		}, {
			resource: "referencegrants"
			object: {
				apiVersion: "security.holos.run/v1alpha1"
				kind:       "ReferenceGrant"
				metadata: {
					name:      "\(Project)-temporal"
					namespace: PlatformController.instance.namespace
				}
				spec: {
					from: [{group: Keycloaks, kind: "GroupAttribute", namespace: Project}]
					to: [{group: Keycloaks, kind: "Instance", name: PlatformController.instance.name}]
				}
			}
		}]
		last: [
			{apiVersion: "\(Capabilities.group)/v1alpha1", kind: "TemporalNamespace", resource: "temporalnamespaces"},
			{apiVersion: "\(Keycloaks)/v1alpha1", kind: "GroupAttribute", resource: "groupattributes"},
			{apiVersion: "\(P.workers.kind.group)/v1alpha1", kind: "WorkerDeployment", resource: P.workers.kind.resource},
			{apiVersion: "\(P.workers.kind.group)/v1alpha1", kind: "Connection", resource: "connections"},
		]
		// A project that is released keeps its workers, as it keeps its other pods.
		list: {
			namespace: P.workers.namespace
			P.workers.list
			value: {}
			released: {}
		}
	}

	// An owner of a project may keep it in Git too, whichever way the project was
	// claimed. It names nothing outside the project, and the rule of its limits
	// holds Argo CD as it holds a person.
	Contracts: TemporalNamespace: {
		group:     Capabilities.group
		resource:  "temporalnamespaces"
		adminRole: "capabilities-temporalnamespaces-edit"
		git:       true
	}
}
