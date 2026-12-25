package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// _MeshGuard is the admission policy project-pods-stay-in-the-mesh. What closes a
// project to the others is enforced by ztunnel in front of each pod
// (ProjectCallers.others, components/project-callers.cue), so a pod that istio-cni
// does not hand to ztunnel would be open to every pod on the cluster. A project's
// owner writes pods, with kubectl or through a controller, and Istio reads the way
// out from the pod's own labels and annotations. The policy refuses those of
// #MeshOptOuts (manifests.cue), the list a claim's files are held to at the render,
// in every namespace with a project's label:
//
//   - on a pod, whoever writes it, so it holds whatever kind made the pod;
//   - in the pod template of Kubernetes' own workload kinds too, so that whoever
//     writes a Deployment is told at once, and not by an event of its ReplicaSet.
//
// A label or an annotation that was there before with the same value stays:
// istio-cni writes one itself on each pod it hands to ztunnel, through the status
// subresource, which the policy does not match and no project role may write.
//
// KRO is exempt, on a cluster that runs it: the pod of a Coder workspace is out of
// the mesh on purpose, with a NetworkPolicy that lets nobody in
// (components/coder), and kro-child-guard says which pods KRO writes.
//
// A waypoint is exempt from one of the list's labels, on a cluster that gives the
// projects waypoints (Capabilities.access): it is a proxy of the mesh itself, and
// istiod takes its pods out of ztunnel with istio.io/dataplane-mode: none. The
// label passes from istiod on the Deployment, from the controller of Deployments on
// the ReplicaSet and from the controller of ReplicaSets on the pod, each of which
// copies what the one before wrote, and from nobody else. What an owner could still
// do is to change a waypoint that is there, so the policy project-waypoints
// (_WaypointGuard) keeps them to these three.
//
// It is in this component since every cluster with the mesh has it.
_MeshGuard: {
	let NAME = "project-pods-stay-in-the-mesh"
	let Waypoints = Capabilities.access.enabled
	let Exempt = [if list.Contains(Cluster.components, "kro") {KRO.admission.users.kro}]

	// Template is the CEL of the pod's metadata in the object at in.
	let Template = {
		in:  string
		out: "(request.resource.resource == 'pods' ? \(in).?metadata : request.resource.resource == 'cronjobs' ? \(in).?spec.?jobTemplate.?spec.?template.?metadata : \(in).?spec.?template.?metadata)"
	}

	// Found is the CEL of a list with a sentence for each of the list's labels, or
	// annotations, that the object has now with a value it may not have.
	let Found = [for FIELD, NOUN in {labels: "label", annotations: "annotation"} for KEY, V in #MeshOptOuts[FIELD] {
		let Value = "[?'\(KEY)']"
		let New = "variables.new.?\(FIELD)\(Value)"
		let Waypoint = [if Waypoints && KEY == "istio.io/dataplane-mode" {" && !variables.waypoint"}, ""][0]
		"\(New).hasValue() && !(\(New).orValue('') in \(json.Marshal(V.allowed))) && variables.old.?\(FIELD)\(Value) != \(New)\(Waypoint) ? \(json.Marshal("the \(NOUN) \(KEY), which \(V.why)")) : ''"
	}]

	ValidatingAdmissionPolicy: (NAME): spec: {
		failurePolicy: "Fail"
		matchConstraints: {
			namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
			resourceRules: [
				for R in [
					{group: "", resources: ["pods", "replicationcontrollers"]},
					{group: "apps", resources: ["daemonsets", "deployments", "replicasets", "statefulsets"]},
					{group: "batch", resources: ["cronjobs", "jobs"]},
				] {
					apiGroups: [R.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: R.resources
					scope:     "Namespaced"
				},
			]
		}
		if len(Exempt) > 0 {
			matchConditions: [{
				name:       "not-exempt"
				expression: "!(request.userInfo.username in \(json.Marshal(Exempt)))"
			}]
		}
		variables: [
			{name: "new", expression: "\((Template & {in: "dyn(object)"}).out).orValue({})"},
			{name: "old", expression: "request.operation == 'UPDATE' ? \((Template & {in: "dyn(oldObject)"}).out).orValue({}) : {}"},
			if Waypoints {
				{name: "waypoint", expression: "variables.new.?labels[?'\(Waypoint.label)'].hasValue() && \(Waypoint.writes)"}
			},
			{name: "found", expression: "[" + strings.Join([for F in Found {"(\(F))"}], ", ") + "].filter(s, s != '')"},
		]
		validations: [{
			expression:        "size(variables.found) == 0"
			message:           "A project's pods stay in the mesh, which keeps the other projects out of them."
			messageExpression: "'The pods of the project ' + request.namespace + ' stay in the mesh, which keeps the other projects out of them. Take away from ' + (request.resource.resource == 'pods' ? 'the pod ' : 'the pod template of ') + (request.name == '' ? object.metadata.?name.orValue('') : request.name) + ' ' + variables.found.join('; ') + '.'"
			reason:            "Forbidden"
		}]
	}
	ValidatingAdmissionPolicyBinding: (NAME): spec: {
		policyName: NAME
		validationActions: ["Deny"]
	}
}

if Capabilities.access.enabled {
	_MeshGuard: _WaypointGuard
}

// Waypoint is how the pods of a waypoint are known. label is the one that istiod
// puts on what it makes for a Gateway, with the Gateway's name. writes is the CEL of
// whether the user makes objects of the kind for istiod's Gateways: istiod the
// Deployment, and Kubernetes the rest from it.
let Waypoint = {
	label: "gateway.networking.k8s.io/gateway-name"
	let Writers = {
		deployments: "\(Istio.namespace):istiod"
		replicasets: "kube-system:deployment-controller"
		pods:        "kube-system:replicaset-controller"
	}
	writes: "(request.userInfo.username == {\(strings.Join([for R, U in Writers {"'\(R)': 'system:serviceaccount:\(U)'"}], ", "))}[?request.resource.resource].orValue(''))"
}

// _WaypointGuard is the admission policy project-waypoints: in a project's
// namespace, only istiod and Kubernetes write the Deployment, the ReplicaSets and
// the pods of a Gateway. The project's owner holds each of these kinds, and could
// else put an image of their own into a pod that is out of the mesh, which every
// pod on the cluster can reach. A write that changes neither the spec nor the
// labels passes, such as an annotation or an owner reference. An owner still
// deletes a pod of a waypoint, and it comes back.
_WaypointGuard: {
	let NAME = "project-waypoints"
	let Labels = {
		in:  string
		out: "(request.resource.resource == 'pods' ? \(in).?metadata.?labels : \(in).?spec.?template.?metadata.?labels).orValue({})"
	}
	ValidatingAdmissionPolicy: (NAME): spec: {
		failurePolicy: "Fail"
		matchConstraints: {
			namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
			resourceRules: [for G, R in {
				"": ["pods", "pods/ephemeralcontainers", "replicationcontrollers"]
				apps: ["daemonsets", "deployments", "replicasets", "statefulsets"]
				batch: ["jobs"]
			} {
				apiGroups: [G]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: R
				scope:     "Namespaced"
			}]
		}
		matchConditions: [{
			name:       "is-of-a-gateway"
			expression: "[object, oldObject].exists(o, o != null && '\(Waypoint.label)' in \((Labels & {in: "dyn(o)"}).out))"
		}, {
			name:       "changes-it"
			expression: "request.operation == 'CREATE' || dyn(object).spec != dyn(oldObject).spec || dyn(object).metadata.?labels != dyn(oldObject).metadata.?labels"
		}, {
			name:       "not-the-platform"
			expression: "!\(Waypoint.writes) || request.?subResource.orValue('') != ''"
		}]
		validations: [{
			expression: "false"
			message:    "The label \(Waypoint.label) is for the waypoint, which the platform runs for the project: nobody else makes or changes its Deployment, its ReplicaSets or its pods."
			reason:     "Forbidden"
		}]
	}
	ValidatingAdmissionPolicyBinding: (NAME): spec: {
		policyName: NAME
		validationActions: ["Deny"]
	}
}
