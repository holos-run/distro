package holos

import "list"

// What a project may write in Temporal's WorkerDeployment, where it has the
// capability temporal (Capabilities.temporal, docs/upstream-kinds.md). The
// program capabilities-temporal-workers makes the pods, and not the controller
// of this component, which serves the platform's own workers alone.
//
// Here are the rules of the kind and the project roles to write and read it.
// The rule of who may use the capability is with the capability's own kind, in
// the site's component capabilities, which adds this one to it
// (Capabilities.handover). The instructions of the capability, in
// holos-run/capabilities, name the same fields: change them together.
//
// No other kind of the group is handed over. A Connection says where a worker
// dials and with which token, so the platform writes it. A
// WorkerResourceTemplate holds an object of another kind, which its controller
// makes.
WorkerRules: {
	let T = Capabilities.temporal
	let POD = "spec.template.spec"
	let SPEC = "dyn(object).spec"
	let TEMPLATE = "\(SPEC).?template.?spec"

	// Containers are both lists of them, as paths and as CEL.
	let Containers = ["containers", "initContainers"]
	let All = "(\(TEMPLATE).?containers.orValue([]) + \(TEMPLATE).?initContainers.orValue([]))"
	let Hooks = ["livenessProbe", "readinessProbe", "startupProbe", "lifecycle.postStart", "lifecycle.preStop"]

	rules: #KindRules & {
		version: "v1alpha1"
		required: list.Concat([
			["spec.workerOptions.connectionRef.name", "\(POD).serviceAccountName"],
			[for C in Containers for F in ["requests.cpu", "requests.memory", "limits.memory"] {"\(POD).\(C)[].resources.\(F)"}],
		])
		allowed: list.Concat([
			[
				"spec.workerOptions.temporalNamespace",
				"spec.minReadySeconds",
				"spec.progressDeadlineSeconds",
				"spec.rollout.strategy",
				"spec.rollout.steps",
				"spec.rollout.gate.encoding",
				"spec.rollout.gate.input",
				"spec.rollout.gate.messageType",
				"spec.rollout.gate.workflowType",
				"spec.sunset.deleteDelay",
				"spec.sunset.scaledownDelay",
				"spec.template.metadata.annotations",
				"spec.template.metadata.labels",
			],
			[for F in [
				"automountServiceAccountToken",
				"enableServiceLinks",
				"imagePullSecrets",
				"topologySpreadConstraints",
				"securityContext.fsGroup",
				"securityContext.fsGroupChangePolicy",
				"securityContext.runAsGroup",
				"securityContext.runAsNonRoot",
				"securityContext.runAsUser",
				"securityContext.supplementalGroups",
				// The types of volume of the restricted Pod Security Standard,
				// without those that storage outside the project is behind.
				"volumes[].name",
				"volumes[].configMap",
				"volumes[].downwardAPI",
				"volumes[].emptyDir",
				"volumes[].persistentVolumeClaim",
				"volumes[].projected",
				"volumes[].secret",
			] {"\(POD).\(F)"}],
			[for C in Containers for F in list.Concat([[
				"args",
				"command",
				"env",
				"envFrom",
				"image",
				"imagePullPolicy",
				"name",
				"ports[].containerPort",
				"ports[].name",
				"ports[].protocol",
				"resources.limits.cpu",
				"resources.limits.ephemeral-storage",
				"resources.requests.ephemeral-storage",
				"securityContext.capabilities.drop",
				"securityContext.readOnlyRootFilesystem",
				"securityContext.runAsGroup",
				"securityContext.runAsNonRoot",
				"securityContext.runAsUser",
				"terminationMessagePath",
				"terminationMessagePolicy",
				"volumeMounts",
				"workingDir",
			], Hooks]) {"\(POD).\(C)[].\(F)"}],
		])
		// The kubelet calls these, so a host would be one that the node reaches.
		refused: [for C in Containers for H in Hooks for F in ["httpGet.host", "tcpSocket.host"] {"\(POD).\(C)[].\(H).\(F)"}]
		values: {
			"spec.workerOptions.connectionRef.name": [T.connection]
			"\(POD).serviceAccountName": [T.serviceAccount]
			"\(POD).restartPolicy": ["Always"]
			"\(POD).securityContext.seccompProfile.type": ["RuntimeDefault"]
			for C in Containers {
				"\(POD).\(C)[].securityContext.allowPrivilegeEscalation": [false]
				"\(POD).\(C)[].securityContext.seccompProfile.type": ["RuntimeDefault"]
			}

			// A container that runs beside the worker.
			"\(POD).initContainers[].restartPolicy": ["Always"]
		}
		most: {
			"spec.replicas":                        10
			"spec.drainingDeployment.replicas":     10
			"\(POD).terminationGracePeriodSeconds": 600
		}
		// The controller's own, and the older way to take AppArmor's profile off
		// a container, which is in a check below for the pods.
		annotations: (TemporalWorkerController.group): []
		labels: (TemporalWorkerController.group): []
		let AppArmor = "container.apparmor.security.beta.kubernetes.io/"
		checks: [
			{
				expression: "\(SPEC).?workerOptions.?temporalNamespace.orValue('') == request.namespace"
				message:    "spec.workerOptions.temporalNamespace has to be the project's name"
			},
			{
				expression: "!\(SPEC).?deployment.hasValue()"
				message:    "write spec.replicas and spec.template, and not spec.deployment"
			},
			{
				expression: "!\(SPEC).?rollout.?gate.?inputFrom.hasValue()"
				message:    "write the input of the gate in spec.rollout.gate.input"
			},
			{
				expression: "\(All).all(c, c.?securityContext.?allowPrivilegeEscalation.orValue(true) == false)"
				message:    "each container has to set securityContext.allowPrivilegeEscalation to false"
			},
			{
				expression: "\(All).all(c, 'ALL' in c.?securityContext.?capabilities.?drop.orValue([]))"
				message:    "each container has to drop ALL in securityContext.capabilities"
			},
			{
				expression: "\(All).all(c, c.?securityContext.?runAsNonRoot.orValue(\(TEMPLATE).?securityContext.?runAsNonRoot.orValue(false)))"
				message:    "securityContext.runAsNonRoot has to be true, for the pod or for each container"
			},
			{
				expression: "\(TEMPLATE).?securityContext.?runAsUser.orValue(1) != 0 && \(All).all(c, c.?securityContext.?runAsUser.orValue(1) != 0)"
				message:    "securityContext.runAsUser may not be 0"
			},
			{
				expression: "\(TEMPLATE).?securityContext.?seccompProfile.?type.hasValue() || \(All).all(c, c.?securityContext.?seccompProfile.?type.hasValue())"
				message:    "securityContext.seccompProfile.type has to be RuntimeDefault, for the pod or for each container"
			},
			{
				expression: "!\(SPEC).?template.?metadata.?annotations.orValue({}).exists(k, k.startsWith('\(AppArmor)'))"
				message:    "take out the annotations \(AppArmor) of the pods"
			},
		]
	}

	objects: #Resources
	if T.enabled {
		let Kind = T.workers.kind
		let NAME = "\(Kind.resource).\(Kind.group)"
		let RULES = rules
		let Admission = #CapabilityAdmission & {
			capability: T.capability
			contact:    Cluster.capabilities.offered[T.capability].contact
			resources: [Kind]
			"rules": (NAME): RULES
		}
		let POLICY = "\(Admission.policy)-\(NAME)"
		objects: {
			ClusterRole: Admission.out.ClusterRole
			ValidatingAdmissionPolicy: (POLICY):        Admission.out.ValidatingAdmissionPolicy[POLICY]
			ValidatingAdmissionPolicyBinding: (POLICY): Admission.out.ValidatingAdmissionPolicyBinding[POLICY]
		}
	}
}
