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
					objects: [for O in K.objects {
						for F, V in O if !list.Contains(["resource", "each"], F) {(F): V}
						if O.each != _|_ {each: {for F, V in O.each if F != "resource" {(F): V}}}
					}]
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

			// Bundled are the ConfigMaps with the certificates of a bundle. The program
			// may not list the ConfigMaps of the cluster.
			let Bundled = [for O in Objects if O.trustBundle != _|_ {O}]
			let Others = {for O in Objects if O.resource != "rolebindings" && O.trustBundle == _|_ {(O.group): (O.resource): true}}
			let Last = {
				for _, K in kits for L in K.last let G = (#APIGroup & {in: L.apiVersion}).out {(G): (L.resource): true}
				for O in Objects if O.each != _|_ let G = (#APIGroup & {in: O.each.apiVersion}).out {(G): (O.each.resource): true}
			}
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
				if len(Bundled) > 0 {
					apiGroups: [""]
					"resources": ["configmaps"]
					verbs: ["create"]
				},
				if len(Bundled) > 0 {
					apiGroups: [""]
					"resources": ["configmaps"]
					resourceNames: (Unique & {in: [for B in Bundled {B.object.metadata.name}]}).out
					verbs: ["get", "patch"]
				},
				if len(Bundled) > 0 {
					apiGroups: ["certificates.k8s.io"]
					"resources": ["clustertrustbundles"]
					resourceNames: (Unique & {in: [for B in Bundled {B.trustBundle.name}]}).out
					verbs: ["get"]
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
			// project and $(name) for the object that one is there for. A list is of no
			// project.
			let Named = [
				for O in Objects {"\(O.id) \(O.group) \(O.resource) \(O.object.metadata.namespace) \(O.object.metadata.name)"},
				for ID, K in kits if K.list != _|_ {"\(ID)  configmaps \(K.list.namespace) \(K.list.name)"},
			]

			// Restarts are the Deployments that the program starts again, with
			// an annotation of their pods and nothing else.
			let Restarts = [for _, K in kits if K.list != _|_ if K.list.restart != _|_ {"\(K.list.namespace)/\(K.list.restart)"}]
			let Kinds = Others & {
				(RBAC): rolebindings: true
				"": configmaps:       true
				if len(Restarts) > 0 {
					apps: deployments: true
				}
			}
			let Same = {
				a:   string
				b:   string
				but: string
				out: "dyn(\(a)).all(k, k == '\(but)' || (k in dyn(\(b)) && dyn(\(a))[k] == dyn(\(b))[k])) && dyn(\(b)).all(k, k == '\(but)' || k in dyn(\(a)))"
			}
			let Restart = strings.Join([
				"request.resource.group == 'apps' && request.resource.resource == 'deployments' && request.operation == 'UPDATE'",
				"(request.namespace + '/' + request.name) in \(json.Marshal(Restarts))",
				(Same & {a: "object.spec", b: "oldObject.spec", but: "template"}).out,
				(Same & {a: "object.spec.template", b: "oldObject.spec.template", but: "metadata"}).out,
				(Same & {a: "object.spec.template.metadata", b: "oldObject.spec.template.metadata", but: "annotations"}).out,
				(Same & {a: "object.spec.template.metadata.?annotations.orValue({})", b: "oldObject.spec.template.metadata.?annotations.orValue({})", but: #CapabilityKit.#listAnnotation}).out,
			], " && ")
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
						if len(Restarts) > 0 {"name": "restart", expression: Restart},
					]
					validations: [{
						let OR = [if len(Restarts) > 0 {"variables.restart || "}, ""][0]
						expression: "\(OR)(request.operation == 'DELETE' ? variables.kit != '' && variables.project != '' : \(json.Marshal(Named)).exists(n, n.replace('$(project)', variables.project).replace('$(name)', variables.labels[?'\(#CapabilityKit.#nameLabel)'].orValue('')) == variables.it))"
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
	//   - each makes the object once for each object of a kind in the project whose
	//     field has value, with $(name) for that one's name. The object is outside the
	//     project, has $(name) in its own name, and goes with the other within a minute.
	//   - trustBundle puts the certificates of a ClusterTrustBundle in one key of the
	//     object, a ConfigMap in the project, and keeps them current.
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
		if each != _|_ {
			object: metadata: name: =~"[$][(]name[)]"
		}
		if trustBundle != _|_ {
			resource: "configmaps"
			object: {
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: namespace: "$(project)"
			}
		}
		hold?: bool
		each?: {
			apiVersion!: string
			kind!:       string
			resource!:   =~"^[a-z]+$"
			field!: [string, ...string]
			value!: string & !=""
		}
		trustBundle?: {name!: string, key!: string}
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
	//
	// names is for a controller that reads its projects as names with commas
	// between them, and takes the place of field, value and released. always are
	// the names that are on the list whatever the projects do, so it is never
	// empty. A project is on it only while its objects with hold are there. restart
	// is the controller's Deployment in namespace, for one that reads the list at
	// its start alone: the program starts it again when the list changes.
	//
	// The controller's component gives the program its rights to the ConfigMap and
	// to the Deployment, with #KitListRights.
	list?: {
		namespace!: string
		name!:      string
		key!:       string
		names?: always!: [string, ...string]
		if names == _|_ {
			field!:    string
			value!:    _
			released!: _
		}
		restart?: string
	}
}

// #KitListRights are the rights of capabilities-projects to the list of a kit and
// to the Deployment that it starts again. The component of the capability's
// controller renders them, in the controller's namespace.
#KitListRights: {
	list: #CapabilityKit.list
	let L = list
	let NAME = "\(Capabilities.projects.name)-list"
	out: {
		// RBAC cannot name an object that is to be made. The program's guard does.
		Role: (NAME): {
			metadata: namespace: L.namespace
			rules: [
				{apiGroups: [""], resources: ["configmaps"], verbs: ["create"]},
				{apiGroups: [""], resources: ["configmaps"], resourceNames: [L.name], verbs: ["get", "patch"]},
				if L.restart != _|_ {
					{apiGroups: ["apps"], resources: ["deployments"], resourceNames: [L.restart], verbs: ["get", "patch"]}
				},
			]
		}
		RoleBinding: (NAME): {
			metadata: namespace: L.namespace
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: NAME}
			subjects: [{
				kind:      "ServiceAccount"
				name:      Capabilities.projects.name
				namespace: Capabilities.projects.namespace
			}]
		}
	}
}

// The labels of each object of a kit, which the program writes.
#CapabilityKit: {
	#label:        "capabilities.holos.run/kit"
	#projectLabel: "capabilities.holos.run/kit-project"

	// #nameLabel is on an object with each, and has the name of the one it is there for.
	#nameLabel: "capabilities.holos.run/kit-name"

	// #listAnnotation is on the pods that list.restart starts again.
	#listAnnotation: "capabilities.holos.run/list"
}
