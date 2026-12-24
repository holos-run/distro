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
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	temporal: {
		enabled: [if Enabled if Cluster.capabilities.offered.temporal != _|_ {Cluster.capabilities.offered.temporal.provider == "temporal"}, false][0]

		name:      "capabilities-temporal"
		namespace: name
		// principal is how the mesh knows it.
		principal: "\(Istio.trustDomain)/ns/\(namespace)/sa/\(name)"
		role:      "\(name)-project"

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
				host:     "\(T.frontend.service).\(T.namespace).svc"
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
}

if Capabilities.temporal.enabled {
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
		]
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
