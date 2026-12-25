package holos

import (
	"encoding/yaml"
	"list"
	"strings"
)

// Provides is the map of what a kind of the cluster's provides, such as
// Postgres, in the platform's own words (the Holos_Capabilities planning
// project, section 3). A project finds what it has by the label
// provides.holos.run/<what>, without knowing which product is behind it:
//
//	kubectl get clusters.postgresql.cnpg.io -l provides.holos.run/postgres
//
// From the map come the label on each kind's definition, which the component
// that installs the kind adds (#ProvidesPatches), and the admission policies
// that label the objects and protect the label (#ProvidesPolicies), which the
// provides-labels component renders. docs/upstream-kinds.md, Label what it
// provides, says how to add a kind.
//
// A label describes an object. It grants nothing, and does not say that the
// object is ready.
Provides: {
	// domain is the labels' prefix.
	domain: "provides.holos.run"

	// kinds are the kinds that provide something, by <resource>.<group>. A
	// kind is here on every cluster, and labelled where its component is.
	kinds: [string]: #ProvidesKind
	kinds: {
		"clusters.postgresql.cnpg.io": {
			component: "cloudnative-pg"
			version:   "v1"
			labels: postgres: {}
		}
		"temporalnamespaces.capabilities.holos.run": {
			component: "capabilities"
			version:   "v1alpha1"
			labels: temporal: {}
		}
		"workerdeployments.temporal.io": {
			component: "temporal-worker-controller-crds"
			version:   "v1alpha1"
			labels: "temporal-worker": {}
		}
	}

	// taken are those of the kinds that this cluster has: of the components it
	// takes (clusterRegistry).
	taken: {
		let Components = [for C in clusterRegistry[Cluster.name] {C.name}]
		for NAME, K in kinds if list.Contains(Components, K.component) {(NAME): K}
	}
}

// #ProvidesKind is one kind of the map.
#ProvidesKind: {
	// component is the component that installs the kind's definition, by its
	// name in the registry. The component adds #ProvidesPatches to its patches.
	component: string
	// version is the version of the kind that the conditions are for. The API
	// server converts a write through another version to it.
	version: =~"^v[0-9]+((alpha|beta)[0-9]+)?$"
	// labels are what an object of the kind provides, by the label's name after
	// the slash. One label for each thing, since an object can provide several.
	labels: [strings.MaxRunes(63) & =~"^[a-z]([-a-z0-9]*[a-z0-9])?$"]: {
		// when is a condition in CEL on the object's own fields, for a label
		// that is true of some objects of the kind alone. Read each field on the
		// way that can be absent as an optional, the spec too:
		// object.?spec.?transport.orValue(''). A condition that fails leaves the
		// object as it is written, without the label.
		when: =~"[^ ]" | *"true"
	}
	labels: {[_]: _, _}
}

// #ProvidesPatches are the patches that put the labels on the definitions of
// the kinds that a component installs: each thing that an object of the kind
// can provide, also where a condition decides.
#ProvidesPatches: {
	component: string
	let COMPONENT = component
	out: [for NAME, K in Provides.kinds if K.component == COMPONENT {
		target: {
			group:   "apiextensions.k8s.io"
			version: "v1"
			kind:    "CustomResourceDefinition"
			name:    NAME
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: NAME
				labels: {for L, _ in K.labels {"\(Provides.domain)/\(L)": "true"}}
			}
		})
	}]
}

// #ProvidesPolicies are the admission policies of a map of kinds, for the
// namespaces with a project's label (holos.run/project):
//
//   - For each kind, a MutatingAdmissionPolicy puts on an object the labels
//     that are true of it, and takes away every other one of the domain. So a
//     project does not write them, and one that it writes, changes or removes
//     is put right.
//   - For each kind, a ValidatingAdmissionPolicy refuses a label that is not
//     true all the same: a mutating webhook that runs later could add one.
//   - For every other kind, a ValidatingAdmissionPolicy refuses the labels.
//
// An object is labelled when the project made it: not one whose owner is a
// controller, nor one that KRO made (kro.run/owned; KRO writes no owner). What a
// controller makes behind an object would otherwise be found beside it. Nor
// is one in a namespace with the label of another project, which is the
// platform's.
//
// A label that is there and does not change is never refused. So a kind that
// leaves the map leaves its objects free to change, and to be deleted.
//
// The policies see a write. An object from before its kind, or its condition,
// was in the map gets its labels at the next one.
#ProvidesPolicies: {
	kinds: [string]: #ProvidesKind

	let KINDS = kinds
	let PREFIX = "\(Provides.domain)/"
	let PROJECT = "holos.run/project"
	let NAMES = "provides-labels"
	let Projects = {matchExpressions: [{key: PROJECT, operator: "Exists"}]}

	// Parts are a kind's resource and group.
	let Parts = {
		name: string
		let S = strings.SplitN(name, ".", 2)
		resource: S[0]
		group:    S[1]
	}

	// Rule matches the writes of a kind through any version, converted to the
	// one of the map.
	let Rule = {
		name:    string
		version: string
		let P = Parts & {"name": name}
		out: {
			namespaceSelector: Projects
			matchPolicy:       "Equivalent"
			resourceRules: [{
				apiGroups: [P.group]
				apiVersions: [version]
				operations: ["CREATE", "UPDATE"]
				resources: [P.resource]
				scope: "Namespaced"
			}]
		}
	}

	// Variables are those that both policies of a kind read. want are the
	// labels that are true of the object.
	let Variables = {
		labels: {...}
		out: [
			{name: "labels", expression: "object.metadata.?labels.orValue({})"},
			{name: "made", expression: strings.Join([
				"namespaceObject.metadata.?labels[?'\(PROJECT)'].orValue('') == request.namespace",
				"!('kro.run/owned' in variables.labels)",
				"!object.metadata.?ownerReferences.orValue([]).exists(r, r.?controller.orValue(false))",
			], " && ")
			},
			{name: "want", expression: "!variables.made ? [] : " + strings.Join([
				for L, C in labels {[if C.when == "true" {"['\(PREFIX)\(L)']"}, "((\(C.when)) ? ['\(PREFIX)\(L)'] : [])"][0]},
			], " + ")
			},
		]
	}

	// Refusal is the validation that no label of the domain is new or changed
	// but those in want, as CEL.
	let Refusal = {
		want: string
		let Old = "(request.operation == 'UPDATE' ? oldObject.metadata.?labels.orValue({}) : {})"
		variables: [
			{name: "old", expression: Old},
			{name: "wrong", expression: "object.metadata.?labels.orValue({}).filter(k, k.startsWith('\(PREFIX)') && !(k in variables.old && variables.old[k] == object.metadata.labels[k]) && !(k in \(want) && object.metadata.labels[k] == 'true'))"},
		]
		validations: [{
			expression:        "size(variables.wrong) == 0"
			message:           "The cluster sets the labels \(PREFIX) itself. Take the label off."
			messageExpression: "'The cluster sets the labels \(PREFIX) itself, and this is not true of the ' + request.kind.kind + ' ' + request.name + ': ' + variables.wrong.join(', ') + '. Take the label off.'"
			reason:            "Forbidden"
		}]
	}

	out: {
		for NAME, K in KINDS {
			let POLICY = "\(NAMES)-\(NAME)"
			let Match = (Rule & {name: NAME, version: K.version}).out
			let Vars = (Variables & {labels: K.labels}).out
			let R = Refusal & {want: "variables.want"}
			MutatingAdmissionPolicy: (POLICY): spec: {
				// A label only describes, so a condition that fails must not
				// refuse a write, such as the one that takes off the last
				// finalizer. The policy below still refuses a label that is
				// written then.
				failurePolicy: "Ignore"
				// Again after a webhook that changes the object, since a
				// condition can read what it changed.
				reinvocationPolicy: "IfNeeded"
				matchConstraints:   Match
				variables:          Vars
				mutations: [{
					patchType: "JSONPatch"
					jsonPatch: expression: strings.Join([
						"(size(variables.want) > 0 && !has(object.metadata.labels) ? [JSONPatch{op: 'add', path: '/metadata/labels', value: {}}] : [])",
						"variables.want.filter(k, variables.labels[?k].orValue('') != 'true').map(k, JSONPatch{op: 'add', path: '/metadata/labels/' + jsonpatch.escapeKey(k), value: 'true'})",
						"variables.labels.filter(k, k.startsWith('\(PREFIX)') && !(k in variables.want)).map(k, JSONPatch{op: 'remove', path: '/metadata/labels/' + jsonpatch.escapeKey(k)})",
					], " + ")
				}]
			}
			MutatingAdmissionPolicyBinding: (POLICY): spec: policyName: POLICY
			ValidatingAdmissionPolicy: (POLICY): spec: {
				failurePolicy:    "Fail"
				matchConstraints: Match
				variables: list.Concat([Vars, R.variables])
				validations: R.validations
			}
			ValidatingAdmissionPolicyBinding: (POLICY): spec: {
				policyName: POLICY
				validationActions: ["Deny"]
			}
		}

		let R = Refusal & {want: "[]"}
		ValidatingAdmissionPolicy: "\(NAMES)-other-kinds": spec: {
			failurePolicy: "Fail"
			matchConstraints: {
				namespaceSelector: Projects
				resourceRules: [{
					apiGroups: ["*"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					// A write of a pod's status keeps the labels that it is
					// sent. Those of the other kinds do not.
					resources: ["*", "pods/status"]
					scope: "Namespaced"
				}]
				if len(KINDS) > 0 {
					excludeResourceRules: [for NAME, _ in KINDS {
						let P = Parts & {name: NAME}
						apiGroups: [P.group]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE"]
						resources: [P.resource]
						scope: "Namespaced"
					}]
				}
			}
			// Almost no write has such a label, and this is asked of them all.
			matchConditions: [{
				name:       "has-label"
				expression: "has(object.metadata) && object.metadata.?labels.orValue({}).exists(k, k.startsWith('\(PREFIX)'))"
			}]
			variables:   R.variables
			validations: R.validations
		}
		ValidatingAdmissionPolicyBinding: "\(NAMES)-other-kinds": spec: {
			policyName: "\(NAMES)-other-kinds"
			validationActions: ["Deny"]
		}
	}
}
