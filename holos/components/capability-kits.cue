package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// Capabilities.projects is the program capabilities-projects of
// holos-run/capabilities. It puts in place what a capability needs in each
// project that uses it, when an owner of the project enables it, with no change
// in Git (docs/project-kits.md).
//
//   - kits are what each capability needs, by the capability's ID
//     (#CapabilityKit). The component that runs the capability adds its own, so
//     the program and this file know no capability by name.
//   - A project gets a kit exactly when the capability's admission rule
//     (#CapabilityAdmission) lets it make the capability's objects. It keeps the
//     kit when the capability is turned off, and the rule freezes what it made.
//   - The program gives the capability's controller its rights in the project, by
//     a RoleBinding of the kit. So it may bind the roles that the kits name, and
//     no other. RBAC cannot say that it does so in projects alone, or for the
//     controller alone. guard, an admission rule for this one user, says it.
//   - namespace is its own, which no project may take (Projects.reserved). Nobody
//     reaches the program there: it serves its health and its metrics.
//
// resources are its rights and the guard. The site's own component capabilities
// renders them beside the program (docs/sites.md).
Capabilities: {
	let Enabled = Capabilities.enabled
	let Registry = Capabilities.registry
	projects: {
		enabled: [if Enabled {Cluster.pins.capabilities.projects != _|_}, false][0]

		name:      "capabilities-projects"
		namespace: name
		user:      "system:serviceaccount:\(namespace):\(name)"

		if enabled {
			let P = Cluster.pins.capabilities.projects
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.projects):\(P.version)@\(P.digest)"
		}

		kits: [ID=strings.MaxRunes(63) & =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"]: #CapabilityKit

		// settings is the file that the program reads. It marks a project as
		// production too (Production, components/production.cue).
		if Production.enabled {settings: production: Production.settings}
		settings: "kits": {
			for ID, K in kits {
				(ID): {
					except: K.except
					objects: [for O in K.objects {for F, V in O if F != "resource" {(F): V}}]
					last: [for L in K.last {apiVersion: L.apiVersion, kind: L.kind}]
					if K.list != _|_ {list: K.list}
				}
			}
		}

		resources: {
			let NAME = name
			let NAMESPACE = namespace
			let USER = user
			let Subjects = [{
				kind:        "ServiceAccount"
				"name":      NAME
				"namespace": NAMESPACE
			}]
			let RBAC = "rbac.authorization.k8s.io"

			// Each object of a kit, with its group, and each kind of last.
			let Objects = [for ID, K in kits for O in K.objects {O, id: ID, group: (#APIGroup & {in: O.object.apiVersion}).out}]
			let Bindings = [for O in Objects if O.resource == "rolebindings" {O}]
			let Others = {for O in Objects if O.resource != "rolebindings" {(O.group): (O.resource): true}}
			let Last = {for _, K in kits for L in K.last let G = (#APIGroup & {in: L.apiVersion}).out {(G): (L.resource): true}}
			let Unique = {in: [...string], out: list.SortStrings([for N, _ in {for I in in {(I): true}} {N}])}

			ClusterRole: (NAME): rules: [
				{
					apiGroups: [""]
					"resources": ["namespaces"]
					verbs: ["get", "list", "watch", if Production.enabled {"patch"}]
				},
				if len(Bindings) > 0 {
					apiGroups: [RBAC]
					"resources": ["rolebindings"]
					verbs: ["create"]
				},
				if len(Bindings) > 0 {
					apiGroups: [RBAC]
					"resources": ["rolebindings"]
					resourceNames: (Unique & {in: [for B in Bindings {B.object.metadata.name}]}).out
					verbs: ["get", "patch"]
				},
				if len(Bindings) > 0 {
					apiGroups: [RBAC]
					"resources": ["clusterroles"]
					resourceNames: (Unique & {in: [for B in Bindings {B.object.roleRef.name}]}).out
					verbs: ["bind"]
				},
				for G, RS in Others {
					apiGroups: [G]
					"resources": (Unique & {in: [for R, _ in RS {R}]}).out
					verbs: ["get", "list", "create", "patch", "delete"]
				},
				for G, RS in Last {
					apiGroups: [G]
					"resources": (Unique & {in: [for R, _ in RS {R}]}).out
					verbs: ["list"]
				},
			]
			ClusterRoleBinding: (NAME): {
				roleRef: {apiGroup: RBAC, kind: "ClusterRole", "name": NAME}
				subjects: Subjects
			}
			Role: (NAME): {
				metadata: "namespace": NAMESPACE
				rules: [{
					apiGroups: ["coordination.k8s.io"]
					"resources": ["leases"]
					verbs: ["get", "create", "update"]
				}, {
					apiGroups: ["", "events.k8s.io"]
					"resources": ["events"]
					verbs: ["create", "patch"]
				}]
			}
			Role: "\(NAME)-capabilities": {
				metadata: "namespace": HolosAPI.namespace
				rules: [{
					apiGroups: [HolosAPI.group]
					"resources": ["capabilities"]
					verbs: ["get", "list", "watch"]
				}]
			}
			for R, NS in {(NAME): NAMESPACE, "\(NAME)-capabilities": HolosAPI.namespace} {
				RoleBinding: (R): {
					metadata: "namespace": NS
					roleRef: {apiGroup: RBAC, kind: "Role", "name": R}
					subjects: Subjects
				}
			}

			// Named are the objects that the program may make and change, as
			// kit, group, resource, namespace and name, with $(project) for the
			// project. A list is of no project.
			let Named = [
				for O in Objects {"\(O.id) \(O.group) \(O.resource) \(O.object.metadata.namespace) \(O.object.metadata.name)"},
				for ID, K in kits if K.list != _|_ {"\(ID)  configmaps \(K.list.namespace) \(K.list.name)"},
			]
			let Kinds = Others & {
				(RBAC): rolebindings: true
				"": configmaps:       true
			}
			let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
			ValidatingAdmissionPolicy: (NAME): {
				metadata: annotations: WAVE
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: [for G, RS in Kinds {
						apiGroups: [G]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": (Unique & {in: [for R, _ in RS {R}]}).out
					}]
					matchConditions: [{
						"name":     "by-\(NAME)"
						expression: "request.userInfo.username == '\(USER)'"
					}]
					variables: [
						{"name": "labels", expression: "(request.operation == 'DELETE' ? oldObject : object).metadata.?labels.orValue({})"},
						{"name": "kit", expression: "variables.labels[?'\(#CapabilityKit.#label)'].orValue('')"},
						{"name": "project", expression: "variables.labels[?'\(#CapabilityKit.#projectLabel)'].orValue('')"},
						{"name": "it", expression: "variables.kit + ' ' + request.resource.group + ' ' + request.resource.resource + ' ' + request.namespace + ' ' + request.name"},
					]
					validations: [{
						expression: "request.operation == 'DELETE' ? variables.kit != '' && variables.project != '' : \(json.Marshal(Named)).exists(n, n.replace('$(project)', variables.project) == variables.it)"
						message:    "\(NAME) makes and changes the objects of the kits alone, and deletes no object without their labels."
						reason:     "Forbidden"
					}, {
						expression: "request.operation == 'DELETE' || variables.project != request.namespace || namespaceObject.metadata.?labels[?'holos.run/project'].orValue('') == request.namespace"
						message:    "\(NAME) works in the namespace of a project alone."
						reason:     "Forbidden"
					}, {
						expression: "request.operation != 'UPDATE' || oldObject.metadata.?labels[?'\(#CapabilityKit.#label)'].orValue('') == variables.kit"
						message:    "\(NAME) takes over no object that somebody else made."
						reason:     "Forbidden"
					}, {
						// What each binding of a kit gives, and to whom.
						expression: strings.Join([
							"request.resource.resource != 'rolebindings'",
							for B in Bindings let S = B.object.subjects[0] {
								"(request.operation != 'DELETE' && request.name == '\(B.object.metadata.name)' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(B.object.roleRef.name)' && object.subjects.size() == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].name == '\(S.name)' && object.subjects[0].?namespace.orValue('') == '\(S.namespace)')"
							},
						], " || ")
						message: "\(NAME) gives a role of a kit to the controller that the kit names, and to nobody else."
						reason:  "Forbidden"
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

// #APIGroup is the group (out) of an apiVersion (in).
#APIGroup: {
	in: string
	out: [if strings.Contains(in, "/") {strings.Split(in, "/")[0]}, ""][0]
}

// #CapabilityKit is what a capability needs in each project that uses it
// (Capabilities.projects). $(project), in any string of an object or of the
// list's value, stands for the project's name.
#CapabilityKit: {
	// except are the projects whose objects Git has, which get nothing here.
	except: [...string]

	// objects are made in their order, so what the controller needs first is
	// first. One outside the project's namespace has $(project) in its name.
	//
	//   - resource is the plural name of the kind.
	//   - hold keeps the object, when the project goes, until the last of the
	//     kinds in last is gone: for the controller's RoleBinding, without which
	//     it could not clean up.
	//   - projects are the only projects that get it, and except those that do not.
	objects: [_, ...] & [...{
		resource!: =~"^[a-z]+$"
		object!: {
			apiVersion!: string
			kind!:       string
			metadata!: {
				name!:      string
				namespace!: string
				labels?: [string]:      string
				annotations?: [string]: string
			}
			...
		}
		if resource == "rolebindings" {
			hold: true
			object: {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "RoleBinding"
				metadata: namespace: "$(project)"
				roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name!: string}
				subjects: [{kind: "ServiceAccount", name!: string, namespace!: string}]
			}
		}
		hold?: bool
		projects?: [string, ...string]
		except?: [...string]
	}]

	// last are the kinds that a project makes with the capability and that its
	// controller cleans up after.
	last: [...{apiVersion!: string, kind!: string, resource!: =~"^[a-z]+$"}]

	// list is a ConfigMap that the controller reads, with the projects that have
	// the kit, in JSON: {"<field>": {"<project>": <value>}}. A project goes on it
	// after its objects are there, and off it before they go. released takes the
	// place of value while the project is released from the cluster.
	list?: {
		namespace!: string
		name!:      string
		key!:       string
		field!:     string
		value!:     _
		released!:  _
	}
}

// The labels of each object of a kit, which the program writes.
#CapabilityKit: {
	#label:        "capabilities.holos.run/kit"
	#projectLabel: "capabilities.holos.run/kit-project"
}
