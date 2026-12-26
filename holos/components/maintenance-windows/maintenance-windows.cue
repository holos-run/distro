package holos

// maintenance-windows installs the kind of the example capability
// (MaintenanceWindows, components/maintenance-windows.cue;
// docs/your-own-capability.md). Copy it to start a capability of your own, and
// change the names there and the definition here.
//
// It needs kro, and holos-api for the Capability that its admission rule
// reads. It offers the capability to nobody: clusters.cue does.

let M = MaintenanceWindows

// Only a cluster that names it renders it, so that cue vet, which evaluates it
// for the example cluster, passes there (tags.cue).
let Taken = Takes["maintenance-windows"]

holos: spec: tasks: {
	if Taken && !Takes.kro {"kro-check":
		"the component maintenance-windows needs kro, which makes its kind, and the cluster \(Cluster.name) does not name it (clusters.cue)"
	}
	if Taken && Takes.kro {(#ResourcesTasks & {resources: _Resources}).tasks}
}

_Resources: #Resources
if Taken {_Resources: {
	// The kind. KRO makes its CRD from this definition, and for each window the
	// objects in resources, here one ConfigMap in the window's namespace.
	ResourceGraphDefinition: (M.definition): spec: {
		schema: {
			apiVersion: M.version
			kind:       M.kind
			group:      M.group
			plural:     M.plural
			scope:      "Namespaced"
			spec: {
				day:       #"string | required=true enum="Monday,Tuesday,Wednesday,Thursday,Friday,Saturday,Sunday" description="The day of the week, in UTC.""#
				startHour: #"integer | required=true minimum=0 maximum=23 description="The hour that the window starts, in UTC.""#
				hours:     #"integer | default=1 minimum=1 maximum=12 description="How many hours the window lasts.""#
			}
			// The project reads the result from the status.
			status: configMap: "${configMap.metadata.name}"
			additionalPrinterColumns: [
				{jsonPath: ".spec.day", name: "Day", type: "string"},
				{jsonPath: ".spec.startHour", name: "Start", type: "integer"},
				{jsonPath: ".spec.hours", name: "Hours", type: "integer"},
				{jsonPath: ".status.state", name: "State", type: "string"},
				{jsonPath: ".status.configMap", name: "ConfigMap", type: "string"},
			]
		}
		resources: [{
			id: "configMap"
			template: {
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: {
					// The prefix keeps a window from the names that others use in
					// the namespace, such as the platform's ConfigMap project.
					name:      "maintenance-window-${schema.metadata.name}"
					namespace: "${schema.metadata.namespace}"
				}
				data: {
					day:       "${schema.spec.day}"
					startHour: "${string(schema.spec.startHour)}"
					hours:     "${string(schema.spec.hours)}"
				}
			}
		}]
	}

	// KRO's right to the kind it makes: it reads the windows, and writes their
	// status, its labels and its finalizer.
	ClusterRole: "\(KRO.release):\(M.definition)": {
		metadata: labels: (KRO.aggregateLabel): "true"
		rules: [{
			apiGroups: [M.group]
			resources: [M.plural, "\(M.plural)/status"]
			verbs: ["get", "list", "watch", "update", "patch"]
		}]
	}

	// The rights of a project's people. A project binds its owners to admin, its
	// editors to edit and its viewers to view, and these roles add the kind to
	// those three. They are in Git because KRO may not write a role that
	// aggregates. Nobody in a project writes a status.
	ClusterRole: "\(M.definition)-edit": {
		metadata: labels: {
			"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
			"rbac.authorization.k8s.io/aggregate-to-admin": "true"
		}
		rules: [{
			apiGroups: [M.group]
			resources: [M.plural]
			verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
		}]
	}
	ClusterRole: "\(M.definition)-view": {
		metadata: labels: "rbac.authorization.k8s.io/aggregate-to-view": "true"
		rules: [{
			apiGroups: [M.group]
			resources: [M.plural]
			verbs: ["get", "list", "watch"]
		}]
	}

	// The admission rule holds the capability's limits for everyone who writes a
	// window (components/capability-admission.cue). It is here, with the kind,
	// and not with the offer in clusters.cue, so it stays when the offer goes.
	(#CapabilityAdmission & {
		capability: M.capability
		resources: [{group: M.group, resource: M.plural}]
	}).out
}}
