package holos

import (
	"list"

	pods "go.holos.run/distro/holos/podrules"
)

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

	// Pods are the rules of the pod template, which another kind has too.
	let Pods = pods.#Restricted & {
		pod: POD
		restart: ["Always"]
	}

	rules: #KindRules & {
		version: "v1alpha1"
		required: list.Concat([
			["spec.workerOptions.connectionRef.name", "\(POD).serviceAccountName"],
			Pods.required,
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
			Pods.allowed,
		])
		refused: Pods.refused
		values: {
			"spec.workerOptions.connectionRef.name": [T.connection]
			"\(POD).serviceAccountName": [T.serviceAccount]
			Pods.values
		}
		most: {
			"spec.replicas":                    10
			"spec.drainingDeployment.replicas": 10
			Pods.most
		}
		// The controller's own.
		annotations: (TemporalWorkerController.group): []
		labels: (TemporalWorkerController.group): []
		checks: list.Concat([[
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
		], Pods.checks])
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
