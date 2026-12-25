package holos

import (
	"encoding/json"
	"strings"
)

// What the operator needs to work in the projects that use tool servers
// (ToolHive.projects, components/toolhive.cue): the namespaces that it takes
// until capabilities-projects wrote the list, that program's rights, who may
// write a tool server, and who may run as the account of its proxy.
let P = ToolHive.projects

_Resources: {
	if P.enabled {
		ConfigMap: (P.defaultConfigMap): {
			metadata: namespace: ToolHive.operator.namespace
			data: (P.listKey):   ToolHive.server.namespace
		}

		(#KitListRights & {list: Capabilities.projects.kits[P.capability].list}).out

		// Who may write a tool server. What may be in one comes with the rules of
		// its kinds, and with them the project's people get their roles
		// (#CapabilityAdmission, rules). Until then the platform team writes them.
		(#CapabilityAdmission & {
			capability: P.capability
			resources: [for R in Cluster.providers.holosAPI.capabilities[P.capability].resources {R}]
			contact: Cluster.providers.holosAPI.capabilities[P.capability].contact
		}).out

		// The proxy in front of a tool server runs as <server>-proxy-runner, which
		// may change that server's StatefulSet, and which the server's own pod is to
		// take calls from alone. In a project only the operator makes a workload that
		// runs as it, and only Kubernetes' own controllers make the pods of that.
		// The operator's Deployment may not be changed by another either, since its
		// pods would run the change under the account. A change of the labels or the
		// annotations of a workload passes, and so does its deletion. ToolHive makes
		// a proxy that was deleted again.
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		let Users = [
			"system:serviceaccount:\(ToolHive.operator.namespace):\(ToolHive.operator.release)",
			"system:serviceaccount:kube-system:deployment-controller",
			"system:serviceaccount:kube-system:replicaset-controller",
		]
		ValidatingAdmissionPolicy: (P.proxyGuard): {
			metadata: annotations: WAVE
			spec: {
				failurePolicy: "Fail"
				matchConstraints: {
					namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
					resourceRules: [for G, RS in {
						"": ["pods", "replicationcontrollers"]
						apps: ["daemonsets", "deployments", "replicasets", "statefulsets"]
						batch: ["cronjobs", "jobs"]
					} {
						apiGroups: [G]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE"]
						resources: RS
						scope:     "Namespaced"
					}]
				}
				variables: [
					{name: "pod", expression: strings.Join([
						"request.resource.resource == 'pods' ? dyn(object).spec",
						"request.resource.resource == 'cronjobs' ? dyn(object).spec.jobTemplate.spec.template.spec",
						"dyn(object).spec.?template.?spec.orValue({})",
					], " : ")
					},
					{name: "account", expression: "variables.pod.?serviceAccountName.orValue('')"},
				]
				validations: [{
					expression: strings.Join([
						"!variables.account.endsWith('\(P.proxyAccount)')",
						"request.userInfo.username in \(json.Marshal(Users))",
						"(request.operation == 'UPDATE' && \(_sameButMetadata))",
					], " || ")
					message:           "Only ToolHive runs a workload as the ServiceAccount of a tool server's proxy."
					messageExpression: "'The ServiceAccount ' + variables.account + ' is for the proxy of a tool server, and only ToolHive runs a workload as one whose name ends in \(P.proxyAccount). Use another ServiceAccount of the project. To change a tool server, change its MCPServer.'"
					reason:            "Forbidden"
				}]
			}
		}
		ValidatingAdmissionPolicyBinding: (P.proxyGuard): {
			metadata: annotations: WAVE
			spec: {
				policyName: P.proxyGuard
				validationActions: ["Deny"]
			}
		}
	}
}
