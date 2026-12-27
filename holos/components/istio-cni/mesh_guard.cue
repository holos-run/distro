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
// It is in this component since every cluster with the mesh has it.
_MeshGuard: {
	let NAME = "project-pods-stay-in-the-mesh"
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
		"\(New).hasValue() && !(\(New).orValue('') in \(json.Marshal(V.allowed))) && variables.old.?\(FIELD)\(Value) != \(New) ? \(json.Marshal("the \(NOUN) \(KEY), which \(V.why)")) : ''"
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
