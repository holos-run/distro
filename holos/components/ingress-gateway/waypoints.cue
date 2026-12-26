package holos

import (
	"encoding/json"
	"strings"
)

// What the waypoints of the projects share, on a cluster where capabilities-access
// makes them (Capabilities.access.waypoint, components/project-access.cue), and what
// holds the program when it makes one. It is beside the rest of what holds that
// program (project-access.cue), and applied after the class of istiod.
//
//   - A waypoint lets in nobody that no rule names. The program writes the rule of a
//     project before the waypoint, and this holds when that rule is away. A waypoint
//     without any rule lets every project in, and the pods behind it take its calls
//     for the project's own.
//   - Each answer has the ID of the request, as at the Gateways.
//   - Its pods are out of ambient, since a waypoint is a proxy of the mesh itself, so
//     no ztunnel is in front of them. They take calls at the port of the mesh alone,
//     where Envoy asks for the caller's certificate, and not at the ports of their
//     health and their metrics. The kubelet still reaches those: Cilium lets a node
//     reach its own pods.
_Waypoints: {
	let A = Capabilities.access
	let W = A.waypoint
	let NAME = "\(A.name)-waypoints"
	let CLASS = "istio-waypoint"
	let Target = {group: "gateway.networking.k8s.io", kind: "GatewayClass", name: CLASS}
	let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}

	resources: {...}
	if W.enabled {
		resources: {
			AuthorizationPolicy: "waypoints-closed": {
				metadata: namespace: Istio.namespace
				spec: {
					targetRefs: [Target]
					action: "ALLOW"
				}
			}
			EnvoyFilter: "waypoints-request-id": {
				metadata: namespace: Istio.namespace
				spec: (RequestLog.#Answer & {target: Target}).out
			}
			CiliumClusterwideNetworkPolicy: "waypoints-take-the-mesh": spec: {
				description: "Lets calls in at a waypoint at the port of the mesh alone"
				endpointSelector: matchLabels: "gateway.networking.k8s.io/gateway-class-name": CLASS
				ingress: [{
					fromEntities: ["cluster"]
					toPorts: [{ports: [{port: "15008", protocol: "TCP"}]}]
				}]
			}

			// The guard. RBAC lets the program write Gateways, Telemetries, labels of a
			// Service and annotations of a Namespace anywhere. It writes the waypoint of a
			// project and what goes with it, and nothing else.
			let Changes = {
				field: string
				keys: [...string]
				let Keys = json.Marshal(keys)
				let Rest = {of: string, out: "\(of).metadata.?\(field).orValue({}).transformMapEntry(k, v, !(k in \(Keys)), {k: v})"}
				out: "\((Rest & {of: "variables.new"}).out) == \((Rest & {of: "variables.old"}).out)"
			}
			let Same = {
				fields: [...string]
				out: strings.Join([for F in fields {"variables.new.metadata.?\(F) == variables.old.metadata.?\(F)"}], " && ")
			}
			ValidatingAdmissionPolicy: (NAME): {
				metadata: annotations: WAVE
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: [for G, R in {
						"gateway.networking.k8s.io": ["gateways"]
						"telemetry.istio.io": ["telemetries"]
						"": ["services", "namespaces"]
					} {
						apiGroups: [G]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": R
					}]
					matchConditions: [{
						"name":     "by-\(A.name)"
						expression: "request.userInfo.username == '\(A.user)'"
					}]
					variables: [
						{name: "deletes", expression: "request.operation == 'DELETE'"},
						{name: "new", expression: "dyn(variables.deletes ? oldObject : object)"},
						{name: "old", expression: "dyn(request.operation == 'CREATE' ? object : oldObject)"},
						{name: "what", expression: "request.resource.resource"},
						// A Namespace is its own.
						{name: "labels", expression: "variables.what == 'namespaces' ? variables.new.metadata.?labels.orValue({}) : dyn(namespaceObject).metadata.?labels.orValue({})"},
						{name: "project", expression: "variables.what == 'namespaces' ? string(variables.new.metadata.name) : request.namespace"},
						{name: "patches", expression: "variables.what in ['services', 'namespaces']"},
					]
					validations: [{
						expression: "variables.labels[?'\(ProjectRoot.projectLabel)'].orValue('') == variables.project"
						message:    "\(A.name) makes a waypoint in a project alone."
						reason:     "Forbidden"
					}, {
						expression: "variables.patches || [object, oldObject].all(o, o == null || dyn(o).metadata.?labels[?'app.kubernetes.io/managed-by'].orValue('') == '\(W.managedBy)') && variables.new.metadata.name == (variables.what == 'gateways' ? '\(W.name)' : 'platform-waypoint')"
						message:    "\(A.name) writes the Gateway \(W.name) and the Telemetry platform-waypoint, with the label app.kubernetes.io/managed-by: \(W.managedBy), and no other."
						reason:     "Forbidden"
					}, {
						// An address or a parameter would change what istiod makes, and an
						// annotation can too.
						expression: "variables.deletes || variables.what != 'gateways' || variables.new.spec.all(k, k in ['gatewayClassName', 'listeners']) && variables.new.spec.gatewayClassName == '\(CLASS)' && variables.new.spec.listeners.size() == 1 && variables.new.spec.listeners.all(l, l.protocol == 'HBONE' && l.port == 15008 && l.?allowedRoutes.?namespaces.?from.orValue('Same') == 'Same') && variables.new.metadata.?annotations.orValue({}).size() == 0"
						message:    "\(A.name) makes a Gateway of the class \(CLASS) alone, with the one listener of the mesh."
						reason:     "Forbidden"
					}, {
						expression: "variables.deletes || variables.what != 'telemetries' || variables.new.spec.all(k, k in ['targetRefs', 'accessLogging']) && variables.new.spec.targetRefs.size() == 1 && variables.new.spec.targetRefs.all(t, t.kind == 'Gateway' && t.name == '\(W.name)')"
						message:    "\(A.name) sets the log of a waypoint alone."
						reason:     "Forbidden"
					}, {
						expression: "!variables.patches || request.operation == 'UPDATE' && variables.new.?spec == variables.old.?spec && \((Same & {fields: ["finalizers", "ownerReferences"]}).out) && (variables.what == 'services' ? \((Same & {fields: ["annotations"]}).out) && \((Changes & {field: "labels", keys: ["istio.io/use-waypoint", "istio.io/use-waypoint-namespace", "istio.io/ingress-use-waypoint"]}).out) : \((Same & {fields: ["labels"]}).out) && \((Changes & {field: "annotations", keys: [W.stateAnnotation, A.accessStateAnnotation]}).out))"
						message:    "\(A.name) changes the labels of a Service that send it through a waypoint, and the annotations \(W.stateAnnotation) and \(A.accessStateAnnotation) of a Namespace, and nothing else of them."
						reason:     "Forbidden"
					}]
				}
			}
			ValidatingAdmissionPolicyBinding: (NAME): {
				metadata: annotations: WAVE
				spec: {
					policyName: NAME
					validationActions: ["Deny"]
				}
			}
		}
	}
}
