package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// What the operator needs to work in the projects that use tool servers
// (ToolHive.projects, components/toolhive.cue): the namespaces that it takes
// until capabilities-projects wrote the list, that program's rights, who may
// write a tool server and what may be in one, who may run as the account of its
// proxy, and the labels of its pods. What each project gets is the kit of the
// capability (components/toolhive.cue). What the capability is, for people and for
// Claude, is tool-servers.cue of the module's root with its SKILL.md, which names the
// same fields and limits: change them together.
let P = ToolHive.projects

_Resources: {
	if P.enabled {
		ConfigMap: (P.defaultConfigMap): {
			metadata: namespace: ToolHive.operator.namespace
			data: (P.listKey):   ToolHive.server.namespace
		}

		(#KitListRights & {list: Capabilities.projects.kits[P.capability].list}).out

		// The kit's Keycloak client of each project is in the operator's namespace, and
		// names the Instance in another one.
		ReferenceGrant: "tool-servers-clients": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [{group: "keycloak.holos.run", kind: "Client", namespace: ToolHive.operator.namespace}]
				to: [{group: "keycloak.holos.run", kind: "Instance", name: PlatformController.instance.name}]
			}
		}

		// Who may write a tool server, and what may be in one. The operator makes the
		// proxy and gives it rights in the project, and the proxy makes the tool
		// server's pod. So a project writes neither pod: a template or a ServiceAccount
		// of its own could run as an account of the platform. How many it may have is in
		// its quota, since all of them are pods in its namespace.
		(#CapabilityAdmission & {
			capability: P.capability
			resources: [for R in Cluster.providers.holosAPI.capabilities[P.capability].resources {R}]
			contact: Cluster.providers.holosAPI.capabilities[P.capability].contact
			rules: "mcpservers.\(P.group)": {
				version: P.version
				let NAME = "dyn(object).metadata.?name.orValue('')"
				let SPEC = "dyn(object).?spec"
				let AUTH = "\(SPEC).?oidcConfigRef"
				let Filled = {in: string, out: strings.Replace(strings.Replace("'\(in)'", "$(project)", "' + request.namespace + '", -1), "$(name)", "' + \(NAME) + '", -1)}
				let Client = (Filled & {in: P.people.client}).out
				let URL = (Filled & {in: P.people.url}).out
				let Word = {in: string, out: strings.Replace(strings.Replace(in, "$(project)", "<the project>", -1), "$(name)", "<the name of the MCPServer>", -1)}
				allowed: [
					"spec.args",
					"spec.env[].name",
					"spec.env[].value",
					"spec.instructions",
					"spec.maxRequestBodySize",
					"spec.mcpPort",
					"spec.oidcConfigRef.resourceUrl",
					"spec.oidcConfigRef.scopes",
					"spec.proxyReadTimeout",
					// ToolHive gives these to the pod of the server too.
					"spec.resourceOverrides.proxyDeployment.imagePullSecrets[].name",
					"spec.resources",
					"spec.secrets[].key",
					"spec.secrets[].name",
					"spec.secrets[].targetEnvName",
				]
				required: ["spec.image", "spec.oidcConfigRef.name", "spec.oidcConfigRef.audience", "spec.authzConfigRef.name", "spec.audit.enabled"]
				values: {
					"spec.oidcConfigRef.name": [P.agents.config, P.people.config]
					"spec.proxyMode": ["streamable-http", "sse"]
					"spec.proxyPort": [P.port]
					"spec.sessionAffinity": ["ClientIP", "None"]
					"spec.transport": ["stdio", "streamable-http", "sse"]
					"spec.trustProxyHeaders": [false]
				}
				checks: list.Concat([[
					{
						// The names of what ToolHive makes for it, mcp-<name>-proxy
						// among them, and the label by which an owner approves a host.
						expression: "\(NAME).matches('^[a-z]([-a-z0-9]{0,48}[a-z0-9])?$') && !\(NAME).endsWith('-proxy') && \(NAME) != 'mcpserver'"
						message:    "metadata.name has at most 50 lower-case letters, digits and hyphens, begins with a letter, does not end in -proxy, and is not mcpserver"
					},
					{
						expression: "!\(SPEC).?image.orValue('').contains('://')"
						message:    "spec.image has to be an image, and not a package that ToolHive builds one from"
					},
					{
						// The kind fills in false.
						expression: "\(SPEC).?audit.?enabled.orValue(false)"
						message:    "spec.audit.enabled has to be true"
					},
					{
						expression: "\(AUTH).?name.orValue('') != '\(P.agents.config)' || \(AUTH).?audience.orValue('') == \(NAME) + '.' + request.namespace"
						message:    "spec.oidcConfigRef.audience of a server for agents has to be <the name of the MCPServer>.<the project>"
					},
					{
						expression: "\(AUTH).?name.orValue('') != '\(P.people.config)' || (\(AUTH).?audience.orValue('') == \(Client) && \(AUTH).?resourceUrl.orValue('') == \(URL))"
						message:    "spec.oidcConfigRef of a server for people has the audience \((Word & {in: P.people.client}).out) and the resourceUrl \((Word & {in: P.people.url}).out)"
					},
					{
						expression: "!\(SPEC).?resourceOverrides.?proxyService.hasValue() && \(SPEC).?resourceOverrides.?proxyDeployment.orValue({}).all(k, k == 'imagePullSecrets')"
						message:    "spec.resourceOverrides may have proxyDeployment.imagePullSecrets alone: the rest of the proxy is the platform's"
					},
				], [for F, W in {
					// What a project might write from ToolHive's own documentation.
					// The list of allowed fields refuses them.
					podTemplateSpec: "take out spec.podTemplateSpec: write env, secrets, args and resources in spec"
					serviceAccount:  "take out spec.serviceAccount: a tool server has no rights in the cluster"
					volumes:         "take out spec.volumes, which are directories of a node: put the files in the image"
					authzConfig:     "take out spec.authzConfig: write an MCPAuthzConfig and name it in spec.authzConfigRef"
				} {
					expression: "!\(SPEC).?\(F).hasValue()"
					message:    W
				}]])
			}
			// The proxy refuses each call that no policy of it permits.
			rules: "mcpauthzconfigs.\(P.group)": {
				version: P.version
				required: ["spec.type", "spec.config"]
				allowed: []
				values: "spec.type": ["cedarv1"]
				checks: [{
					expression: "dyn(object).?spec.?config.?policies.orValue([]).size() > 0"
					message:    "spec.config.policies needs a policy: without one nobody may call a tool"
				}]
			}
		}).out

		// The labels of a tool server's own pod (ToolHive.projects.serverLabel). Its proxy
		// has a name of ToolHive's already. A pod of a project's own that says it is
		// one is only closed to everybody. Fail, since a pod without the label would be
		// open to the project.
		MutatingAdmissionPolicy: (P.podLabels): spec: {
			failurePolicy:      "Fail"
			reinvocationPolicy: "IfNeeded"
			matchConstraints: {
				namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
				resourceRules: [{
					apiGroups: [""]
					apiVersions: ["v1"]
					operations: ["CREATE"]
					resources: ["pods"]
					scope: "Namespaced"
				}]
			}
			matchConditions: [{
				name:       "a-tool-server"
				expression: "object.metadata.?labels[?'toolhive'].orValue('') == 'true' && object.metadata.?labels[?'app'].orValue('') != '' && object.metadata.?labels[?'app.kubernetes.io/name'].orValue('') != 'mcpserver'"
			}]
			mutations: [{
				patchType: "ApplyConfiguration"
				applyConfiguration: expression: "Object{metadata: Object.metadata{labels: {'\(P.serverLabel)': 'true', 'app.kubernetes.io/name': string(object.metadata.labels['app'])}}}"
			}]
		}
		MutatingAdmissionPolicyBinding: (P.podLabels): spec: policyName: P.podLabels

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
