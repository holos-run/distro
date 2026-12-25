package holos

import (
	"list"
	"strings"
)

// #RestoreRoom are the admission policies that keep the room for one restore in
// a project's quota (the Open_The_First_Set planning project, Limits). A restore
// makes a second Cluster of CloudNativePG beside the first, so a project that has
// used all of its limits could not make one. The ResourceQuota is the project's
// limits with the room on top (#QuotaHard, clusters.cue), and its annotation
// holos.run/restore-room says how much of each figure is the room.
//
// A write that would take a figure past the limit and into the room is refused,
// with a sentence that names the figure, what is in use, and the room. These may
// use it:
//
//   - a Cluster that recovers from a backup (spec.bootstrap.recovery), when it is
//     made;
//   - the volumes and pods that CloudNativePG makes. Those of every other Cluster
//     were counted when the Cluster was written.
//
// A pod may also use it while a restore has: when more is in use than the
// limit. Otherwise a pod of the project's app that restarts beside a restored
// database could not come back.
//
// The room for the project's waypoint is held in the same way, where the cluster
// gives the projects waypoints (Capabilities.access.waypoint): it is on top of both,
// in an annotation of its own. The waypoint's pods may use it. Once the state on the
// Namespace says that they run, they are in what is in use, so the room is no longer
// kept, and the project has what it had. An owner cannot change that annotation.
//
// The quota is what bounds a project, and refuses what goes past the room,
// whoever writes. These policies divide what is inside it, by the figures that
// the quota had a moment before. So writes at the same moment can take some of the room,
// and a rule that fails lets the write through rather than stop a project's pods.
// A quota with no annotation has no room, and the policies refuse nothing.
#RestoreRoom: {
	// containerDefaults are the LimitRange's of each project, for a Cluster that
	// states no resources.
	containerDefaults: _

	let QUOTA = "platform-quota-ask-site-owners"
	let ROOM = "holos.run/restore-room"
	let OPERATOR = "system:serviceaccount:\(ProjectCallers.operator.namespace):\(ProjectCallers.operator.serviceAccount)"
	let WP = Capabilities.access.waypoint
	let JOBS = "system:serviceaccount:kube-system:job-controller"

	// JobRole is the label that CloudNativePG puts on the pods of its jobs, one
	// of which brings the data back.
	let JobRole = "cnpg.io/jobRole"

	// Sum adds up quantities, as a number.
	let Sum = {
		list: string
		item: string
		out:  "\(list).map(c, quantity(string(\(item))).asApproximateFloat()).sum()"
	}

	// PodWant is what a pod asks for of one resource, as the quota counts it: what
	// the pod states for itself, or else the larger of its containers together
	// with its sidecars and each init container.
	let PodWant = {
		on:   "requests" | "limits"
		what: "cpu" | "memory"
		let Item = "c.?resources.?\(on)[?'\(what)'].orValue('0')"
		let Inits = "object.spec.?initContainers.orValue([])"
		let Main = (Sum & {list: "object.spec.containers", item: Item}).out
		let Sidecars = (Sum & {list: "\(Inits).filter(c, c.?restartPolicy.orValue('') == 'Always')", item: Item}).out
		out: "object.spec.?resources.?\(on)[?'\(what)'].hasValue() ? quantity(string(object.spec.resources.\(on)['\(what)'])).asApproximateFloat() : ([\(Main) + \(Sidecars)] + \(Inits).map(c, quantity(string(\(Item))).asApproximateFloat())).max()"
	}

	// ClusterWant is what the instances of a Cluster ask for together. O is
	// object or oldObject.
	let ClusterWant = {
		O:   string
		one: string
		out: "double(\(O).spec.?instances.orValue(1)) * (\(one))"
	}
	let ClusterFigures = {
		O: string
		let On = O
		let Resource = {
			on:       string
			what:     string
			fallback: string
			out: (ClusterWant & {"O": On, one: "quantity(string(\(On).spec.?resources.?\(on)[?'\(what)'].orValue(\(fallback)))).asApproximateFloat()"}).out
		}
		let Size = "\(On).spec.?storage.?size.orValue('0')"
		let Wal = "\(On).spec.?walStorage.?size.orValue('0')"
		out: {
			"requests.cpu": (Resource & {on: "requests", what: "cpu", fallback: "\(On).spec.?resources.?limits[?'cpu'].orValue('\(containerDefaults.request.cpu)')"}).out
			"requests.memory": (Resource & {on: "requests", what: "memory", fallback: "\(On).spec.?resources.?limits[?'memory'].orValue('\(containerDefaults.request.memory)')"}).out
			"limits.memory": (Resource & {on: "limits", what: "memory", fallback: "'\(containerDefaults.limit.memory)'"}).out
			pods: (ClusterWant & {"O": On, one: "1.0"}).out
			"requests.storage": (ClusterWant & {"O": On, one: "quantity(string(\(Size))).asApproximateFloat() + quantity(string(\(Wal))).asApproximateFloat() + " + (Sum & {list: "\(On).spec.?tablespaces.orValue([])", item: "c.storage.?size.orValue('0')"}).out}).out
		}
	}
	let New = (ClusterFigures & {O: "object"}).out
	let Old = (ClusterFigures & {O: "oldObject"}).out

	// Kinds are the kinds whose objects take room.
	let Kinds = {
		"pods": {
			group:   ""
			version: "v1"
			operations: ["CREATE"]
			unless: "request.userInfo.username == '\(OPERATOR)' || request.userInfo.username == '\(JOBS)' && '\(JobRole)' in object.metadata.?labels.orValue({})" + [if WP.enabled {" || request.userInfo.username == 'system:serviceaccount:kube-system:replicaset-controller' && 'gateway.networking.k8s.io/gateway-name' in object.metadata.?labels.orValue({})"}, ""][0]
			// afterRestore lets a pod use the room once a restore has.
			afterRestore: true
			want: {
				"requests.cpu": (PodWant & {on: "requests", what: "cpu"}).out
				"requests.memory": (PodWant & {on: "requests", what: "memory"}).out
				"limits.memory": (PodWant & {on: "limits", what: "memory"}).out
				pods: "1.0"
			}
		}
		"persistentvolumeclaims": {
			group:   ""
			version: "v1"
			operations: ["CREATE", "UPDATE"]
			unless:       "request.userInfo.username == '\(OPERATOR)'"
			afterRestore: false
			let Size = {O: string, out: "quantity(string(\(O).spec.?resources.?requests[?'storage'].orValue('0'))).asApproximateFloat()"}
			want: "requests.storage": "\((Size & {O: "object"}).out) - (request.operation == 'UPDATE' ? \((Size & {O: "oldObject"}).out) : 0.0)"
		}
		"clusters": {
			group:   "postgresql.cnpg.io"
			version: "v1"
			operations: ["CREATE", "UPDATE"]
			unless:       "request.operation == 'CREATE' ? object.spec.?bootstrap.?recovery.hasValue() : object.spec == oldObject.spec"
			afterRestore: false
			want: {
				for F, W in New {(F): "\(W) - (request.operation == 'UPDATE' ? \(Old[F]) : 0.0)"}
				"count/clusters.postgresql.cnpg.io": "request.operation == 'CREATE' ? 1.0 : 0.0"
			}
		}
	}

	// Also names the waypoint in what a person reads.
	let Also = [if WP.enabled {" and for the waypoint of the project"}, ""][0]
	let Projects = {matchExpressions: [{key: "holos.run/project", operator: "Exists"}]}

	out: {
		for RESOURCE, K in Kinds {
			let POLICY = "restore-room-" + strings.Join([RESOURCE, if K.group != "" {K.group}], ".")
			let Figures = [for F, W in K.want {figure: F, want: W}]
			ValidatingAdmissionPolicy: (POLICY): spec: {
				failurePolicy: "Ignore"
				paramKind: {apiVersion: "v1", kind: "ResourceQuota"}
				matchConstraints: {
					namespaceSelector: Projects
					matchPolicy:       "Equivalent"
					resourceRules: [{
						apiGroups: [K.group]
						apiVersions: [K.version]
						operations: K.operations
						resources: [RESOURCE]
						scope: "Namespaced"
					}]
				}
				matchConditions: [{
					name:       "not-the-restore"
					expression: "!(\(K.unless))"
				}]
				variables: list.Concat([
					[{name: "rooms", expression: "params.metadata.?annotations[?'\(ROOM)'].orValue('').split(',')"}],
					[if WP.enabled {name: "waypoint", expression: "namespaceObject.metadata.?annotations[?'\(WP.stateAnnotation)'].orValue('Starting').startsWith('Starting') ? params.metadata.?annotations[?'\(WP.roomAnnotation)'].orValue('').split(',') : []"}],
					list.Concat([for I, X in Figures {
						let Prefix = "\(X.figure)="
						let N = "\(I)"
						let Number = {of: string, out: "quantity(string(\(of))).asApproximateFloat()"}
						let Of = {rooms: string, out: "(variables.\(rooms).filter(r, r.startsWith('\(Prefix)')).map(r, r.substring(\(len(Prefix)))) + ['0'])[0]"}
						let Limit = strings.Join(["\((Number & {of: "variables.hard\(N)"}).out) - \((Number & {of: "variables.room\(N)"}).out)", if WP.enabled {(Number & {of: "variables.waypoint\(N)"}).out}], " - ")
						let Used = (Number & {of: "variables.used\(N)"}).out
						[
							{name: "room\(N)", expression: (Of & {rooms: "rooms"}).out},
							if WP.enabled {name: "waypoint\(N)", expression: (Of & {rooms: "waypoint"}).out},
							{name: "hard\(N)", expression: "string(params.spec.?hard[?'\(X.figure)'].orValue('0'))"},
							{name: "used\(N)", expression: "string(params.?status.?used[?'\(X.figure)'].orValue('0'))"},
							{name: "want\(N)", expression: X.want},
							// A sum of thousandths of a CPU is a float, so the
							// comparison allows for a tenth of one.
							{name: "over\(N)", expression: strings.Join([
								[if WP.enabled {"(variables.room\(N) != '0' || variables.waypoint\(N) != '0')"}, "variables.room\(N) != '0'"][0],
								"variables.want\(N) > 0.0",
								"\(Used) + variables.want\(N) > \(Limit) + 0.0001",
								if K.afterRestore {"\(Used) <= \(Limit) + 0.0001"},
							], " && ")
							},
						]
					}]),
					[{name: "over", expression: strings.Join([for I, X in Figures {
						let Too = [if WP.enabled {" + (variables.waypoint\(I) == '0' ? '' : ' and ' + variables.waypoint\(I))"}, ""][0]
						"(variables.over\(I) ? ['\(X.figure): ' + variables.used\(I) + ' in use of ' + variables.hard\(I) + ', of which ' + variables.room\(I)\(Too) + ' is kept'] : [])"
					}], " + ")
					}],
				])
				validations: [{
					expression:        "size(variables.over) == 0"
					message:           "The project has no room for this in its limits. The rest is kept for one restore of a database\(Also). See the ResourceQuota \(QUOTA)."
					messageExpression: "'The project ' + request.namespace + ' has no room in its limits for this ' + request.kind.kind + ' (' + variables.over.join('; ') + '). What is kept is for one restore of a database\(Also). Delete something that the project does not need, or ask for a higher limit: the annotation holos.run/ask of the ResourceQuota \(QUOTA) says how.'"
					reason:            "Forbidden"
				}]
			}
			ValidatingAdmissionPolicyBinding: (POLICY): spec: {
				policyName: POLICY
				paramRef: {name: QUOTA, parameterNotFoundAction: "Allow"}
				validationActions: ["Deny"]
			}
		}

		// The label by which the pods above are known is CloudNativePG's alone.
		let LABEL = "restore-room-jobs"
		ValidatingAdmissionPolicy: (LABEL): spec: {
			failurePolicy: "Fail"
			matchConstraints: {
				namespaceSelector: Projects
				resourceRules: [{
					apiGroups: ["batch"]
					apiVersions: ["v1"]
					operations: ["CREATE", "UPDATE"]
					resources: ["jobs"]
					scope: "Namespaced"
				}]
			}
			matchConditions: [{
				name:       "has-label"
				expression: "request.userInfo.username != '\(OPERATOR)' && '\(JobRole)' in object.spec.template.?metadata.?labels.orValue({}) && !(request.operation == 'UPDATE' && '\(JobRole)' in oldObject.spec.template.?metadata.?labels.orValue({}))"
			}]
			validations: [{
				expression: "false"
				message:    "The label \(JobRole) is for the jobs that CloudNativePG makes. Take it off the pods of this Job."
				reason:     "Forbidden"
			}]
		}
		ValidatingAdmissionPolicyBinding: (LABEL): spec: {
			policyName: LABEL
			validationActions: ["Deny"]
		}
	}
}
