package holos

import (
	"encoding/json"
	"strings"
)

// _AppObjectRules hold what a project's people, and a repository of theirs, may
// write of a Service, a ConfigMap and a ServiceAccount (docs/project-git.md, What
// is held), on a cluster where Git may have these kinds.
//
//   - project-app-objects: an object of the platform's is not theirs to write, a
//     Service stays in the cluster, and a ServiceAccount has no rights by a name in
//     it: no Secret of its own, and no identity of a cloud.
//     Argo CD writes none of them in a released project, as project-root-git-writes
//     says of the other kinds.
//   - project-platform-accounts: no workload of theirs runs as a ServiceAccount of
//     the platform's.
//
// They hold a person as they hold Argo CD, so a file in Git gives nobody more than
// kubectl does. They do not hold the platform's controllers, nor its own
// Applications, which write with the same account of Argo CD's: Argo CD puts the
// name of the Application in each object that it writes (Track), and that of an
// Application outside its own namespace begins with <namespace>_, which no name of
// another one can.
//
// A change passes when what it would refuse was there before.
_AppObjectRules: {
	let R = ProjectRoot
	let W = _ProjectWriters
	let ARGO = KRO.admission.users.argoCD
	let OBJECTS = "project-app-objects"
	let ACCOUNTS = "project-platform-accounts"

	let Track = "metadata.?annotations[?'argocd.argoproj.io/tracking-id'].orValue('')"
	let Tracked = "(object == null ? oldObject.\(Track) : object.\(Track))"

	let MatchConditions = [
		// A request to delete a collection asks once with no object, and then for
		// each object.
		{name: "an-object", expression: "object != null || oldObject != null"},
		W.people,
		W.cluster,
		{
			name:       "not-the-platform"
			expression: "request.userInfo.username == '\(ARGO)' ? \(Tracked) == '' || \(Tracked).startsWith(request.namespace + '_') : !(\(W.platform))"
		},
	]

	// Made is the CEL of whether the platform or a controller of it made the object at
	// in: KRO, the platform's own Application of the project, or the controller of a
	// kind that is none of Kubernetes' own workloads, such as CloudNativePG's
	// Cluster. An app of a project can make objects too, such as the driver of a Spark
	// job, and those are owned by a Pod, a Deployment or a Job.
	let Made = {
		in: string
		out: "(" + strings.Join([
			"\(in).metadata.?labels[?'\(KRO.instanceKindLabel)'].hasValue()",
			"\(in).\(Track).startsWith('project-' + request.namespace + ':')",
			"\(in).metadata.?ownerReferences.orValue([]).exists(r, r.apiVersion.split('/')[0].contains('.'))",
		], " || ") + ")"
	}

	// Names are the platform's names (ProjectRoot.git.platformNames). People may write the
	// ServiceAccount default, such as to name the Secret that pulls images. It has
	// no rights.
	let Names = "\(json.Marshal({for K, V in R.git.platformNames {(strings.ToLower(K) + "s"): V}}))[?variables.kind].orValue([])"
	let Proxy = "\(ToolServerProxyAccount)"

	// Clouds are the domains of the annotations and labels by which a ServiceAccount
	// gets an identity of a cloud: of AWS, Google Cloud and Azure.
	let Clouds = "^([^/]*[.])?(amazonaws[.]com|gke[.]io|azure[.]workload[.]identity)/"
	let Cloud = {
		field: "annotations" | "labels"
		out:   "object.metadata.?\(field).orValue({}).all(k, !k.matches('\(Clouds)') || (oldObject != null && oldObject.metadata.?\(field)[?k].orValue('') == object.metadata.\(field)[k]))"
	}

	// Name is the object's own name. The request has none when it makes an object with
	// generateName, and when it deletes a collection, which asks for each object.
	let Name = {name: "name", expression: "(object == null ? oldObject : object).metadata.?name.orValue('')"}
	let What = "request.kind.kind + ' ' + variables.name"

	let Workloads = {
		"": ["pods", "replicationcontrollers"]
		apps: ["daemonsets", "deployments", "replicasets", "statefulsets"]
		batch: ["cronjobs", "jobs"]
	}

	let Policies = {
		(OBJECTS): {
			matchConstraints: {
				resourceRules: [{
					apiGroups: [""]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: ["configmaps", "serviceaccounts", "services"]
				}]
				namespaceSelector: matchExpressions: [{key: R.projectLabel, operator: "Exists"}]
			}
			matchConditions: MatchConditions
			variables: [
				Name,
				{name: "kind", expression: "request.resource.resource"},
				{name: "git", expression: "request.userInfo.username == '\(ARGO)'"},
				{name: "named", expression: "(variables.name in \(Names) && (variables.git || variables.name != 'default')) || (variables.kind == 'serviceaccounts' && variables.name.endsWith('\(Proxy)'))"},
				{name: "made", expression: "oldObject != null && \((Made & {in: "oldObject"}).out)"},
				{name: "spec", expression: "variables.kind == 'services' && object != null ? dyn(object).?spec.orValue({}) : {}"},
				{name: "oldSpec", expression: "variables.kind == 'services' && oldObject != null ? dyn(oldObject).?spec.orValue({}) : {}"},
				// open are the fields of a Service that open it to the outside.
				{
					name: "open"
					expression: "[" + strings.Join([
						"!(variables.spec.?type.orValue('ClusterIP') in ['ClusterIP', 'ExternalName']) && variables.spec.?type != variables.oldSpec.?type ? 'the type ' + variables.spec.type : ''",
						// The hosts that an owner approved hold an ExternalName
						// (OutsideHosts).
						for F in #ServiceRefusedFields if F != "externalName" {
							"variables.spec.?\(F).hasValue() && variables.spec.?\(F) != variables.oldSpec.?\(F) && !(variables.spec.\(F) in [dyn(''), dyn([])]) ? '\(F)' : ''"
						},
						"variables.spec.?ports.orValue([]).exists(p, p.?nodePort.orValue(0) != 0 && !variables.oldSpec.?ports.orValue([]).exists(o, o.?nodePort.orValue(0) == p.nodePort)) ? 'a nodePort' : ''",
					], ", ") + "].filter(f, f != '')"
				},
			]
			validations: [
				{
					expression:        "!variables.git || object == null || namespaceObject.metadata.?labels[?'\(R.releasedLabel)'].orValue('') != 'true'"
					messageExpression: "'Argo CD may not ' + request.operation.lowerAscii() + ' ' + \(What) + ' in project ' + request.namespace + ': the project is released.'"
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.named && !variables.made"
					messageExpression: "\(What) + ' in project ' + request.namespace + ' is the platform\\'s, or belongs to an object that made it, so ' + (variables.git ? 'a repository of the project' : request.userInfo.username) + ' may not ' + request.operation.lowerAscii() + ' it. Use another name, or change the object that made it.'"
					reason:            "Forbidden"
				},
				{
					expression:        "size(variables.open) == 0"
					messageExpression: "\(What) + ' in project ' + request.namespace + ' may not set ' + variables.open.join(', ') + ': a Service of a project is reached from the cluster alone. Use the type ClusterIP. The platform team makes the way in from outside.'"
					reason:            "Forbidden"
				},
				{
					expression:        "variables.kind != 'serviceaccounts' || object == null || dyn(object).?secrets.orValue([]).all(s, oldObject != null && s in dyn(oldObject).?secrets.orValue([]))"
					messageExpression: "\(What) + ' in project ' + request.namespace + ' may not name secrets. Use imagePullSecrets for an image, and name another Secret in the pod that needs it.'"
					reason:            "Forbidden"
				},
				{
					expression:        "variables.kind != 'serviceaccounts' || object == null || (\((Cloud & {field: "annotations"}).out) && \((Cloud & {field: "labels"}).out))"
					messageExpression: "\(What) + ' in project ' + request.namespace + ' may not ask for an identity of a cloud, with an annotation or a label of amazonaws.com, gke.io or azure.workload.identity. Ask the platform team.'"
					reason:            "Forbidden"
				},
			]
		}

		// Each ServiceAccount of the namespace is a param, one at a time, since a rule
		// can look up nothing by a name that it reads. default is always there, so the
		// names are asked once, with it.
		(ACCOUNTS): {
			paramKind: {apiVersion: "v1", kind: "ServiceAccount"}
			matchConstraints: {
				resourceRules: [for G, RS in Workloads {
					apiGroups: [G]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: RS
					scope:     "Namespaced"
				}]
				namespaceSelector: matchExpressions: [{key: R.projectLabel, operator: "Exists"}]
			}
			matchConditions: MatchConditions
			let Account = {
				in: string
				let Pod = "(request.resource.resource == 'pods' ? dyn(\(in)).spec : request.resource.resource == 'cronjobs' ? dyn(\(in)).spec.jobTemplate.spec.template.spec : dyn(\(in)).spec.?template.?spec.orValue({}))"
				out: "\(Pod).?serviceAccountName.orValue('')"
			}

			// ForPods are the platform's ServiceAccounts that are there for the project's own
			// pods: Temporal's, which a worker proves itself with.
			let ForPods = [if Capabilities.temporal.enabled {Capabilities.temporal.serviceAccount}]
			variables: [
				Name,
				{name: "account", expression: (Account & {in: "object"}).out},
				{name: "same", expression: "oldObject != null && variables.account == \((Account & {in: "oldObject"}).out)"},
				{name: "named", expression: "variables.account in \(json.Marshal([for N in R.git.platformNames.ServiceAccount if N != "default" {N}]))"},
			]
			validations: [{
				expression:        "variables.same || variables.account in \(json.Marshal(ForPods)) || !(params.metadata.name == 'default' ? variables.named : params.metadata.name == variables.account && !variables.named && \((Made & {in: "params"}).out))"
				messageExpression: "\(What) + ' in project ' + request.namespace + ' may not run as the ServiceAccount ' + variables.account + ', which is the platform\\'s or belongs to an object that made it. Give the app a ServiceAccount of its own.'"
				reason:            "Forbidden"
			}]
		}
	}

	if R.git.enabled {
		// In the wave before the definition, as the root's own.
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		for NAME, SPEC in Policies {
			ValidatingAdmissionPolicy: (NAME): {
				metadata: annotations: WAVE
				spec: SPEC & {failurePolicy: "Fail"}
			}
			ValidatingAdmissionPolicyBinding: (NAME): {
				metadata: annotations: WAVE
				spec: {
					policyName: NAME
					validationActions: ["Deny"]
					if NAME == ACCOUNTS {
						paramRef: {
							selector: {}
							parameterNotFoundAction: "Allow"
						}
					}
				}
			}
		}
	}
}
