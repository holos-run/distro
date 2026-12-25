package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// #CapabilityAdmission is the admission rule of a capability the platform
// team built (the Capability_Catalog planning project), whose kinds people,
// agents and Argo CD write with the Kubernetes API: one
// ValidatingAdmissionPolicy and its two bindings, which hold what the
// Capability object says of who may use it. holos-api asks the same question
// for the kinds that only it writes, such as StaticSite, which need no rule.
//
// It is part of what installs the kinds, and not of what registers the
// capability (providers.holosAPI.capabilities, clusters.cue), so the rule
// stays when the registration goes. The component that installs the kinds adds
// out to its resources:
//
//	_Resources: #Resources & (#CapabilityAdmission & {
//		capability: "widgets"
//		resources: [{group: "example.com", resource: "widgets"}]
//	}).out
//
// What it holds, for each project, a namespace whose holos.run/project label
// is its own name:
//
//   - A create is refused unless the capability is available to the project
//     and enabled for it: the access is Open, or Limited with the project in
//     projects, and it is on by default, or the project is in enabledProjects,
//     or its owners enabled it in the console, which the platform broker says
//     on the namespace (ProjectRoot.enabledCapabilities).
//     Without the object, or once the object is being deleted, every create
//     is refused.
//   - A change is refused in the same cases, so what a project made keeps
//     running as it is. A write that changes the metadata or the status alone
//     passes, so labels, finalizers and controllers go on, and so does one that
//     takes a finalizer off an object that is being deleted. Give each served
//     version of a kind the same defaults: the API server fills in a default
//     before it asks the rule, and a write through a version with one more
//     changes the object.
//   - Without the object a change passes: the API server refuses a write whose
//     parameter is missing before the rule can look at it, and a finalizer
//     could then never be removed. So keep the object, with access Withdrawn,
//     until nobody has one.
//   - A change of the scale subresource is a change. A write of the status
//     subresource, a read and a delete are never refused.
//   - A namespace with the project label of another, as the Secrets Manager
//     makes, is no project, and is refused the same. One
//     with no such label belongs to the platform team, and the rule does not
//     look at it.
//
// It holds for everyone, Argo CD and agents included: an instance held in Git
// shows as a failed sync while it is frozen. exempt is for a controller of the
// kind that writes the spec, or the scale, of an object that is there. Never
// exempt one that writes what a project tells it to, such as the
// HorizontalPodAutoscaler's: a project could scale a frozen object with it.
//
// holos-api reports the rule as the condition Enforced of the Capability. It
// takes only this shape for it: no match conditions, since it cannot read
// them; a binding by the object's name, with parameterNotFoundAction Deny for
// a create; and the scale covered. It does not read the CEL.
//
// A kind that another project wrote, such as CloudNativePG's Cluster, is handed
// over with rules beside it, of what a project may write in it (#KindRules,
// kind-rules.cue; docs/upstream-kinds.md). They are a policy of their own, so
// the rule above keeps its shape. out then has the project roles that write and
// read the kinds with rules too.
#CapabilityAdmission: {
	// capability is the ID of the capability, the Capability's name.
	capability: strings.MaxRunes(63) & =~"^[a-z]([-a-z0-9]*[a-z0-9])?$"
	// resources are the kinds it holds, each namespaced: the resources of
	// the Capability. None is Kubernetes' own but its CronJob, which only
	// rules make safe to hand over (components/provides-labels/scheduled-jobs.cue).
	resources: [_, ...] & [...{
		group:    "batch" | =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)+$" & !~"(^|[.])k8s[.]io$" & !=HolosAPI.group
		resource: =~"^[a-z]([-a-z0-9]*[a-z0-9])?$"
		if group == "batch" {
			resource: "cronjobs"
		}
	}]
	// rules are what a project may write in a kind that the platform did not
	// write itself, by the kind's <resource>.<group>.
	rules: [string]: #KindRules
	// exempt are the ServiceAccounts that may change an object whatever the
	// capability says, for a controller that writes its own objects' spec.
	// They may not create one where a project may not.
	exempt: [...#ServiceAccountUser]
	// makers are the ServiceAccounts that may also create one where a project may
	// not, for a controller that makes the kind as the inside of another
	// capability's, such as KRO's, which makes a CloudNativePG Cluster behind a
	// Database. That capability then says who may have it. Never one that writes
	// what a project tells it to, such as Argo CD's.
	makers: [...#ServiceAccountUser]
	// own is CEL that is true for a write of the platform's own objects of the kind in
	// a project's namespace, by an account that also writes what a project tells it
	// to, such as Argo CD's. It passes as a write of makers does (#KindRules.own).
	own?: string & !=""
	// editors is whether a project's editors write the kinds with rules. Without it
	// only its owners do.
	editors: bool | *true
	// contact is whom a refusal by the rules of a kind says to ask. It is
	// written here, and not read from the Capability, since those rules hold
	// also when the Capability is gone.
	contact: =~"^[^\n]+$" | *"your platform team"

	// policy is the policy's name, and the start of its bindings' names and of
	// the names of the kinds' own policies.
	policy: "capability-\(capability)"
	// roles are the ClusterRoles of the kinds with rules, for a project's
	// owners and editors (editors), and for its viewers. A kind's Contracts entry names
	// edit as its adminRole.
	roles: {
		edit: "\(policy)-edit"
		view: "\(policy)-view"
	}

	let CAPABILITY = capability
	let KINDS = resources
	let EXEMPT = list.Concat([exempt, makers])
	let MAKERS = makers
	let OWN = [if own != _|_ {own}]
	let WRITERS = ["admin", if editors {"edit"}]
	let POLICY = policy
	let ROLES = roles
	let CONTACT = contact
	let LABEL = "holos.run/project"
	let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}

	// The refusal's words are holos-api's (capabilityRefusal,
	// internal/provider/holos/capabilityaccess.go of holos-run/holos-api),
	// which the console says too: a change here is a change there.
	let CANNOT = " cannot use the capability \(CAPABILITY) on the cluster \(Cluster.name): "

	// Rules match the operations on the kinds and, for a change, on their
	// scale.
	let Rules = {
		operations: [...string]
		scale: bool
		out: [for R in KINDS {
			apiGroups: [R.group]
			apiVersions: ["*"]
			"operations": operations
			"resources": [R.resource, if scale {"\(R.resource)/scale"}]
			scope: "Namespaced"
		}]
	}
	let Projects = {matchExpressions: [{key: LABEL, operator: "Exists"}]}

	// out are the rule's objects, in the wave before the kinds, so it holds
	// before a kind it matches is served.
	out: {...}
	if !HolosAPI.enabled {
		out: "the admission rule of the capability \(CAPABILITY) needs holos-api, which holds the Capability it reads, and the cluster \(Cluster.name) does not run it: without its kind every write is refused (pins/\(Cluster.name).cue)"
	}
	out: {
		ValidatingAdmissionPolicy: (POLICY): {
			metadata: annotations: WAVE
			spec: {
				failurePolicy: "Fail"
				paramKind: {apiVersion: "\(HolosAPI.group)/v1alpha1", kind: "Capability"}
				matchConstraints: {
					namespaceSelector: Projects
					resourceRules: (Rules & {operations: ["CREATE", "UPDATE"], scale: true}).out
				}
				variables: [
					{name: "project", expression: "namespaceObject.metadata.?labels[?'\(LABEL)'].orValue('')"},
					// A capability that is being deleted is gone, as holos-api
					// reads it.
					{name: "gone", expression: "has(dyn(params).metadata.deletionTimestamp)"},
					// A message with a line break in it is not used.
					{name: "contact", expression: "params.?spec.?contact.orValue('') == '' ? 'your platform team' : params.spec.contact.replace('\\n', ' ')"},
					{name: "access", expression: "params.?spec.?access.orValue('')"},
					{name: "available", expression: "variables.access == 'Open' || (variables.access == 'Limited' && variables.project in params.spec.?projects.orValue([]))"},
					// The annotation counts only where the platform broker runs,
					// whose admission policy holds who may write it
					// (HolosBroker.choicesGuard).
					{name: "enabled", expression: strings.Join([
						"params.?spec.?enabledByDefault.orValue(true)",
						"variables.project in params.spec.?enabledProjects.orValue([])",
						if HolosBroker.enabled {"'\(CAPABILITY)' in namespaceObject.metadata.?annotations[?'\(ProjectRoot.enabledCapabilities.annotation)'].orValue('').split(',')"},
					], " || ")
					},
					// same is whether a change leaves all but the metadata and
					// the status as it was.
					{name: "same", expression: _sameButMetadata},
					// ending is whether a change lets an object that is being
					// deleted go, by taking a finalizer off it. It passes
					// whatever same says, since a version with a default of its
					// own makes every write through it differ, and the delete
					// would hang.
					{name: "ending", expression: "has(dyn(oldObject).metadata.deletionTimestamp) && size(dyn(object).metadata.?finalizers.orValue([])) < size(dyn(oldObject).metadata.?finalizers.orValue([]))"},
					// why says why the project may not use it, and is empty when
					// it may.
					{name: "why", expression: strings.Join([
						"variables.gone ? 'the cluster does not offer it. Ask your platform team.'",
						"variables.access == 'Withdrawn' ? 'the platform team is taking it away. Ask ' + variables.contact + '.'",
						"!variables.available ? 'it is limited to other projects. Ask ' + variables.contact + '.'",
						"!variables.enabled ? 'it is not enabled for the project. An owner of the project enables it in the Holos console, or ask ' + variables.contact + '.'",
						"''",
					], " : ")
					},
				]
				validations: [{
					expression: strings.Join([
						"(request.operation == 'UPDATE' && (variables.gone || variables.same || variables.ending || request.userInfo.username in \(json.Marshal(EXEMPT))))",
						if len(MAKERS) > 0 {"(request.operation == 'CREATE' && request.userInfo.username in \(json.Marshal(MAKERS)))"},
						for E in OWN {"(\(E))"},
						"(variables.project == request.namespace && variables.why == '')",
					], " || ")
					message: "The project cannot use the capability \(CAPABILITY) on the cluster \(Cluster.name)."
					messageExpression: strings.Join([
						"variables.project == request.namespace",
						" ? 'The project ' + variables.project + '\(CANNOT)' + variables.why",
						" : 'The namespace ' + request.namespace + '\(CANNOT)it is not a project. Use the namespace of a project.'",
					], "")
					reason: "Forbidden"
				}]
			}
		}
		// Two bindings, since what a missing object means is a binding's to
		// say: it refuses a create, and passes a change.
		ValidatingAdmissionPolicyBinding: {
			for B in [
				{name: "create", operations: ["CREATE"], scale: false, missing: "Deny"},
				{name: "change", operations: ["UPDATE"], scale: true, missing: "Allow"},
			] {
				"\(POLICY)-\(B.name)": {
					metadata: annotations: WAVE
					spec: {
						policyName: POLICY
						validationActions: ["Deny"]
						matchResources: {
							namespaceSelector: Projects
							resourceRules: (Rules & {operations: B.operations, scale: B.scale}).out
						}
						paramRef: {
							name:                    CAPABILITY
							namespace:               HolosAPI.namespace
							parameterNotFoundAction: B.missing
						}
					}
				}
			}
		}
	}

	// The policy of each kind with rules, and the project roles of those kinds.
	// Kubernetes adds the rules to its own roles by the labels: admin, which a
	// project's owners have, edit, its editors (editors), and view.
	for NAME, RULES in rules {
		let Kind = [for R in KINDS if "\(R.resource).\(R.group)" == NAME {R}]
		if len(Kind) == 0 {
			out: "the capability \(CAPABILITY) has rules for \(NAME), which is none of its resources"
		}
		if len(Kind) > 0 {
			out: (#KindRulesPolicy & {
				"capability": CAPABILITY
				"contact":    CONTACT
				group:        Kind[0].group
				resource:     Kind[0].resource
				"rules":      RULES
				// A dot is in no capability's ID, so the name is no other
				// capability's.
				name: "\(POLICY)-\(NAME)"
			}).out
		}
	}
	let Ruled = [for R in KINDS for NAME, RULES in rules if "\(R.resource).\(R.group)" == NAME {R, scales: RULES.scale != _|_}]
	if len(Ruled) > 0 {
		let To = {in: [...string], out: {for K in in {"rbac.authorization.k8s.io/aggregate-to-\(K)": "true"}}}
		out: ClusterRole: {
			(ROLES.edit): {
				metadata: labels: (To & {in: WRITERS}).out
				"rules": [for R in Ruled {
					apiGroups: [R.group]
					resources: [R.resource, if R.scales {"\(R.resource)/scale"}]
					verbs: ["create", "delete", "deletecollection", "patch", "update"]
				}]
			}
			(ROLES.view): {
				metadata: labels: (To & {in: ["admin", "edit", "view"]}).out
				"rules": [for R in Ruled {
					apiGroups: [R.group]
					resources: [R.resource]
					verbs: ["get", "list", "watch"]
				}]
			}
		}
	}
}

// #CapabilitySpecOf is what a cluster says of a capability (in) as the spec of
// its Capability (out): the same, without a list of projects, of lists or of
// forms that is empty.
//
// An apply that writes an empty list leaves it on the object with no owner, so
// no later apply takes it away. The Holos API's definition refuses a list that
// is not read, so once such a capability becomes Open, or on by default, each
// apply is refused. Argo CD then shows the Application as Synced and changes
// nothing (found on marina on 2026-12-23). No list means the same as an empty
// one, since access and enabledByDefault are always written.
#CapabilitySpecOf: {
	in: {...}
	let Lists = ["projects", "enabledProjects", "lists", "forms"]
	out: {
		for K, V in in if !list.Contains(Lists, K) {(K): V}
		for K in Lists if in[K] != _|_ if len(in[K]) > 0 {(K): in[K]}
	}
}
