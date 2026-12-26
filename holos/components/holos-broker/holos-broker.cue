package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// holos-broker is the platform broker (HolosBroker,
// components/holos-broker.cue), as the platform team installs it through
// GitOps: the namespace holos-broker, the broker's ServiceAccount,
// StatefulSet of one replica and status ConfigMap, the empty Secret its
// enrollment token is applied to, its egress policy, the ClaimPolicy kind
// and the cluster's claim policy, and the broker's rights but the two that
// are a root's (DelegatedWrites.roles.brokerOwners, ProjectRoot.names.seedBinding).
//
// It follows holos-run/agent's deploy/holos-broker.yaml of the release the
// cluster pins, with three differences: the egress policy allows the Holos
// hosts by name, the Kubernetes API and the two Backends of delegated
// writes, where the release's allows any address on 443 and 6443; the pod
// trusts the cluster's private root, which signs the Backends'
// certificates; and the rights are section 8's, not the release's alone.
let B = HolosBroker
let NS = B.namespace
let PA = PlatformAuthenticator
let PR = ProjectRoot
let CP = B.claimPolicy
let EU = B.emergencyUpdate

holos: spec: tasks: {
	// A field that is not there fails the render with the words of the problem.
	if len(Stops.problems) > 0 {"stops-check": strings.Join(Stops.problems, "; ")}
}

holos: spec: tasks: (#ResourcesTasks & {resources: {
	// Restricted, outside the mesh: the broker serves nothing, and reaches
	// the Holos hosts at their public names, the Kubernetes API, and the
	// Backends through the authenticator's Gateway. Argo CD neither prunes
	// nor deletes it: the volume in it holds the site's identity, and the
	// Secret the token a Cluster Admin applied, neither of them in git.
	Namespace: (NS): metadata: {
		labels: B.labels & {"pod-security.kubernetes.io/enforce": "restricted"}
		annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
	}

	ServiceAccount: (B.name): metadata: {
		namespace: NS
		labels:    B.labels
	}

	// The Secret the broker enrolls from: empty here, and Argo CD ignores
	// its data (registry.cue), so the token a Cluster Admin applies with the
	// console's one kubectl command is neither shown as a difference nor
	// emptied by a sync, and never enters git (Platform_Broker_Agent
	// interview Q19). Once the broker enrolled it deletes the Secret, and
	// Argo CD makes it again, empty.
	Secret: (B.secret): {
		apiVersion: "v1"
		metadata: {
			namespace: NS
			labels:    B.labels
		}
	}

	// The broker writes its conditions here, as JSON under status.json. It
	// is made with no data, so a sync leaves what the broker wrote.
	ConfigMap: (B.status): metadata: {
		namespace: NS
		labels:    B.labels
	}

	// The broker keeps what it holds of each placement here, as JSON under
	// placements.json. It is made with no data, so a sync leaves what the
	// broker wrote.
	ConfigMap: (B.placements): metadata: {
		namespace: NS
		labels:    B.labels
	}

	// The projects claimed in git, which the broker reports to the console and
	// reads as a file. The kubelet brings a change to the pod, so the broker
	// does not restart for one.
	if B.gitProjects.enabled {
		ConfigMap: (B.gitProjects.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.gitProjects.key): json.Indent(json.Marshal(B.gitProjects.report), "", "  ")
		}
	}

	// The hosts that no owner can approve, which the broker reads as a file too.
	if B.hostLists.enabled {
		ConfigMap: (B.hostLists.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.hostLists.key): json.Indent(json.Marshal(B.hostLists.lists), "", "  ")
		}
	}

	// The paths that no owner can open to programs, which the broker reads as a file
	// too.
	if B.pathLists.enabled {
		ConfigMap: (B.pathLists.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.pathLists.key): json.Indent(json.Marshal(B.pathLists.lists), "", "  ")
		}
	}

	// What the platform team stopped in Git (Stops), which the broker writes to its
	// log, and which the controllers that run apps and agents read. An older broker
	// lifts none of them.
	if Stops.kept {
		ConfigMap: (Stops.list.name): {
			metadata: {
				namespace: Stops.list.namespace
				labels:    B.labels
			}
			data: (Stops.list.key): Stops.list.value
		}
		// The right of the controllers that obey to read both lists (Stops.readers).
		if len(Stops.readers) > 0 {
			let Subjects = [for _, R in Stops.readers {kind: "ServiceAccount", name: R.serviceAccount, namespace: R.namespace}]
			ClusterRole: (Stops.role): {
				metadata: labels: B.labels
				rules: [{
					apiGroups: [""]
					resources: ["namespaces"]
					verbs: ["get", "list", "watch"]
				}]
			}
			ClusterRoleBinding: (Stops.role): {
				metadata: labels: B.labels
				roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: Stops.role}
				subjects: Subjects
			}
			Role: (Stops.role): {
				metadata: {namespace: Stops.list.namespace, labels: B.labels}
				rules: [{
					apiGroups: [""]
					resources: ["configmaps"]
					resourceNames: [Stops.list.name]
					verbs: ["get", "list", "watch"]
				}]
			}
			RoleBinding: (Stops.role): {
				metadata: {namespace: Stops.list.namespace, labels: B.labels}
				roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: Stops.role}
				subjects: Subjects
			}
		}
	}

	// The kinds whose objects the broker deletes for a person, which it reads as a
	// file too, and its read of Argo CD's Applications.
	if B.deletes.enabled {
		ConfigMap: (B.deletes.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.deletes.key): json.Indent(json.Marshal(B.deletes.lists), "", "  ")
		}
		ClusterRole: (B.deletes.role): {
			metadata: labels: B.labels
			rules: [{
				apiGroups: ["argoproj.io"]
				resources: ["applications"]
				verbs: ["get"]
			}]
		}
		ClusterRoleBinding: (B.deletes.role): {
			metadata: labels: B.labels
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     B.deletes.role
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
	}

	// What each project may spend on models in a day, which the broker reads as a file
	// too, and reports to the console.
	if B.modelBudgets.enabled {
		ConfigMap: (B.modelBudgets.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.modelBudgets.key): json.Indent(json.Marshal(B.modelBudgets.lists), "", "  ")
		}
	}

	// The limits of a project and their maximums, which the broker reads as a
	// file too, and its read of the quota that holds them in each project.
	if B.limits.enabled {
		ConfigMap: (B.limits.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			data: (B.limits.key): json.Indent(json.Marshal(B.limits.lists), "", "  ")
		}
		ClusterRole: (B.limits.role): {
			metadata: labels: B.labels
			rules: [{
				apiGroups: [""]
				resources: ["resourcequotas"]
				resourceNames: [B.limits.quota]
				verbs: ["get", "list", "watch"]
			}]
		}
		ClusterRoleBinding: (B.limits.role): {
			metadata: labels: B.labels
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     B.limits.role
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
	}

	// In its own namespace the broker reads and deletes its provisioning
	// Secret, reads and patches its status and its placements, and reads
	// its claim policy.
	Role: (B.ownRole): {
		metadata: {
			namespace: NS
			labels:    B.labels
		}
		rules: [
			{
				apiGroups: [""]
				resources: ["secrets"]
				resourceNames: [B.secret]
				verbs: ["get", "delete"]
			},
			{
				apiGroups: [""]
				resources: ["configmaps"]
				resourceNames: [B.status, B.placements]
				verbs: ["get", "patch"]
			},
			{
				apiGroups: [CP.group]
				resources: [CP.plural]
				verbs: ["get", "list", "watch"]
			},
		]
	}
	RoleBinding: (B.ownRole): {
		metadata: {
			namespace: NS
			labels:    B.labels
		}
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "Role"
			name:     B.ownRole
		}
		subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
	}

	// What the cluster offers its projects, where it runs the Holos API: the
	// broker reads the Capability objects in the Holos API's namespace, and
	// nothing else there.
	if B.capabilities.enabled {
		Role: (B.capabilities.name): {
			metadata: {
				namespace: B.capabilities.namespace
				labels:    B.labels
			}
			rules: [{
				apiGroups: [B.capabilities.group]
				resources: [B.capabilities.resource]
				verbs: ["get", "list", "watch"]
			}]
		}
		RoleBinding: (B.capabilities.name): {
			metadata: {
				namespace: B.capabilities.namespace
				labels:    B.labels
			}
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     B.capabilities.name
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
	}

	// What the projects made with the capabilities (B.projectObjects): the
	// broker reads each kind that a Capability lists. The aggregation
	// controller writes the rules of the bound role. This does not render
	// them, since Argo CD would see an empty list as a difference.
	if B.projectObjects.enabled {
		ClusterRole: (B.projectObjects.aggregate): {
			metadata: labels: B.labels
			aggregationRule: clusterRoleSelectors: [{matchLabels: (B.projectObjects.label): "true"}]
		}
		ClusterRoleBinding: (B.projectObjects.aggregate): {
			metadata: labels: B.labels
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     B.projectObjects.aggregate
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
		if len(B.projectObjects.kinds) > 0 {
			ClusterRole: (B.projectObjects.role): {
				metadata: labels: B.labels & {(B.projectObjects.label): "true"}
				rules: [for GROUP, R in B.projectObjects.kinds {
					apiGroups: [GROUP]
					resources: list.SortStrings([for RESOURCE, _ in R {RESOURCE}])
					verbs: ["get", "list", "watch"]
				}]
			}
		}
	}

	// How many objects the projects made with the capabilities (B.usage): the
	// broker lists each kind that a Capability offers. The bound role is one as
	// above.
	if B.usage.enabled {
		ClusterRole: (B.usage.aggregate): {
			metadata: labels: B.labels
			aggregationRule: clusterRoleSelectors: [{matchLabels: (B.usage.label): "true"}]
		}
		ClusterRoleBinding: (B.usage.aggregate): {
			metadata: labels: B.labels
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     B.usage.aggregate
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
		if len(B.usage.kinds) > 0 {
			ClusterRole: (B.usage.role): {
				metadata: labels: B.labels & {(B.usage.label): "true"}
				rules: [for GROUP, R in B.usage.kinds {
					apiGroups: [GROUP]
					resources: list.SortStrings([for RESOURCE, _ in R {RESOURCE}])
					verbs: ["list"]
				}]
			}
		}
	}

	// A deleted project's certificate Secret, where the cluster has static
	// sites: RBAC cannot hold a right to a form of name, so the policy does.
	if B.sites.enabled {
		Role: (B.sites.name): {
			metadata: {
				namespace: B.sites.namespace
				labels:    B.labels
			}
			rules: [{
				apiGroups: [""]
				resources: ["secrets"]
				verbs: ["delete"]
			}]
		}
		RoleBinding: (B.sites.name): {
			metadata: {
				namespace: B.sites.namespace
				labels:    B.labels
			}
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     B.sites.name
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}
		ValidatingAdmissionPolicy: (B.sites.name): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				failurePolicy: "Fail"
				matchConstraints: resourceRules: [{
					apiGroups: [""]
					apiVersions: ["*"]
					operations: ["DELETE"]
					resources: ["secrets"]
				}]
				// Its own namespace's Secret, ownRole holds by name.
				matchConditions: [
					{name: "broker", expression: "request.userInfo.username == '\(B.username)'"},
					{name: "not-its-own", expression: "request.namespace != '\(NS)'"},
				]
				let Form = strings.Split(B.sites.secret, "%s")
				validations: [{
					// The Certificate's name is the Secret's without the last
					// part of the form.
					expression: strings.Join([
						"request.namespace == '\(B.sites.namespace)'",
						"request.name.matches('^\(Form[0])[a-z0-9-]+\(Form[1])$')",
						"oldObject.metadata.?annotations[?'cert-manager.io/certificate-name'].orValue('') + '\(Form[1])' == request.name",
						"!(request.name in \(json.Marshal(B.sites.claims)))",
					], " && ")
					messageExpression: "'The platform broker may delete only the Secret of a deleted console project\\'s certificate, \(strings.Replace(B.sites.secret, "%s", "<project>", 1)) in \(B.sites.namespace), and not Secret ' + request.name + ' in namespace ' + request.namespace"
					reason:            "Forbidden"
				}]
			}
		}
		ValidatingAdmissionPolicyBinding: (B.sites.name): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: B.sites.name
				validationActions: ["Deny"]
			}
		}
	}

	// The emergency update, unless the platform opts out: the broker reads
	// and patches its own StatefulSet, by its name, and records an event on
	// it. The policy below holds the patch to the image.
	if EU.enabled {
		Role: (EU.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			rules: [
				{
					apiGroups: ["apps"]
					resources: ["statefulsets"]
					resourceNames: [B.name]
					verbs: ["get", "patch"]
				},
				{
					apiGroups: [""]
					resources: ["events"]
					verbs: ["create"]
				},
			]
		}
		RoleBinding: (EU.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     EU.name
			}
			subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
		}

		// The broker's account may change the image of its one container, to
		// an image of the broker's own repository by digest, and nothing else
		// of any StatefulSet, DaemonSet or Deployment: not the command, an
		// environment variable, a mount or the service account. Each map is
		// compared key by key, so a field a later Kubernetes adds is held
		// too.
		ValidatingAdmissionPolicy: (EU.name): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				failurePolicy: "Fail"
				matchConstraints: resourceRules: [{
					apiGroups: ["apps"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: ["statefulsets", "statefulsets/*", "deployments", "deployments/*", "daemonsets", "daemonsets/*"]
				}]
				matchConditions: [{name: "broker", expression: "request.userInfo.username == '\(B.username)'"}]
				// same is that the maps new and old hold the same keys and
				// values but at the key but.
				let same = {
					new:  string
					old:  string
					but:  string
					expr: "\(new).all(k, k == '\(but)' || (k in \(old) && \(new)[k] == \(old)[k])) && \(old).all(k, k in \(new))"
				}
				variables: [
					{name: "own", expression: "request.operation == 'UPDATE' && request.resource.resource == 'statefulsets' && request.?subResource.orValue('') == '' && request.namespace == '\(NS)' && request.name == '\(B.name)'"},
					{name: "containers", expression: "variables.own ? object.spec.template.spec.containers : []"},
					{name: "oldContainers", expression: "variables.own ? oldObject.spec.template.spec.containers : []"},
				]
				validations: [
					{
						expression:        "variables.own"
						messageExpression: "'The platform broker may change the image of its own StatefulSet \(B.name), and may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + request.name"
						reason:            "Forbidden"
					},
					{
						expression: "!variables.own || (" + strings.Join([
							for F in ["labels", "annotations"] {
								"object.metadata.?\(F).orValue({}) == oldObject.metadata.?\(F).orValue({})"
							},
							for F in ["finalizers", "ownerReferences"] {
								"object.metadata.?\(F).orValue([]) == oldObject.metadata.?\(F).orValue([])"
							},
							(same & {new: "object.spec", old: "oldObject.spec", but: "template"}).expr,
							(same & {new: "object.spec.template", old: "oldObject.spec.template", but: "spec"}).expr,
							(same & {new: "object.spec.template.spec", old: "oldObject.spec.template.spec", but: "containers"}).expr,
							"variables.containers.size() == 1 && variables.oldContainers.size() == 1",
							(same & {new: "variables.containers[0]", old: "variables.oldContainers[0]", but: "image"}).expr,
						], " && ") + ")"
						message: "The platform broker may change only the image of its own StatefulSet \(B.name), and nothing else of it"
						reason:  "Forbidden"
					},
					{
						expression: "!variables.own || variables.containers.all(c, c.image.matches('^\(strings.Replace(EU.repository, ".", "[.]", -1))@sha256:[0-9a-f]{64}$'))"
						message:    "The platform broker may set its image only to one of \(EU.repository), by digest"
						reason:     "Forbidden"
					},
				]
			}
		}
		ValidatingAdmissionPolicyBinding: (EU.name): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: EU.name
				validationActions: ["Deny"]
			}
		}
	}

	// Across the cluster the broker reads Namespaces: kube-system, whose
	// UID it reports to the console as the cluster's identity, a released
	// root's, to report DELETED once it is gone, and one made by hand that a
	// claim adopts, with the marker ConfigMap in it, by its name. It patches
	// Namespaces, which namespaceLabel, below, holds to the one label key
	// that marks a namespace for adoption and to what the owners of a project
	// claimed in Git enabled, and deletes ClusterRoles, which
	// release, below, holds to a released project's writes identity grant.
	ClusterRole: (B.role): {
		metadata: labels: B.labels
		rules: [
			{
				apiGroups: [""]
				resources: ["namespaces"]
				verbs: ["get", "patch"]
			},
			{
				apiGroups: [""]
				resources: ["configmaps"]
				resourceNames: [B.adoptMarker]
				verbs: ["get"]
			},
			{
				apiGroups: ["rbac.authorization.k8s.io"]
				resources: ["clusterroles"]
				verbs: ["delete"]
			},
		]
	}
	ClusterRoleBinding: (B.role): {
		metadata: labels: B.labels
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     B.role
		}
		subjects: [{kind: "ServiceAccount", name: B.name, namespace: NS}]
	}

	// The project agent's provisioning Secret, by server-side apply, and a
	// read of the agent's status ConfigMap, on those names alone; at a
	// release, the delete of the project agent, by its name, and the list and
	// delete of RoleBindings, whose delete release, below, holds to the ones
	// that give people access. It binds
	// nobody here: each root binds it to the broker in its own namespace
	// (ProjectRoot.names.seedBinding), so the broker holds no Secret,
	// ConfigMap or RoleBinding right on the whole cluster.
	ClusterRole: (B.seed.role): {
		metadata: labels: B.labels
		rules: [{
			apiGroups: [""]
			resources: ["secrets"]
			resourceNames: [B.seed.secret]
			verbs: ["create", "patch"]
		}, {
			apiGroups: [""]
			resources: ["configmaps"]
			resourceNames: [B.seed.status]
			verbs: ["get"]
		}, {
			apiGroups: [HolosAgent.group]
			resources: [HolosAgent.plural]
			resourceNames: [HolosAgent.names.agent]
			verbs: ["delete"]
		}, {
			apiGroups: ["rbac.authorization.k8s.io"]
			resources: ["rolebindings"]
			verbs: ["list", "delete"]
		}]
	}

	// release holds the broker's deletes of RoleBindings and ClusterRoles
	// to what a released root's namespace gives people access by: the
	// RoleBindings of the owners, the editors and the viewers in a root's
	// namespace (ProjectRoot.cut), and a root's writes identity grant, by their names (ProjectRoot.names) and the marks KRO
	// and the root definition put on them; and, once KRO labelled the
	// namespace as released (ProjectRoot.releasedLabel), each RoleBinding a
	// person made there by hand: any with a subject that is not a
	// ServiceAccount of the namespace itself, which its workloads run as,
	// but for the two roles the platform binds to its own accounts. The
	// broker deletes nothing else of either kind.
	ValidatingAdmissionPolicy: (B.release): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: ["rbac.authorization.k8s.io"]
				apiVersions: ["*"]
				operations: ["DELETE"]
				resources: ["rolebindings", "clusterroles"]
			}]
			matchConditions: [{name: "broker", expression: "request.userInfo.username == '\(B.username)'"}]
			let Bindings = strings.Join([for NAME in PR.cut {"'" + strings.Replace(NAME, "%s", "' + request.namespace + '", -1) + "'"}], ", ")
			let Identity = strings.Split(PR.names.identityRole, "%s")
			let Subject = strings.Join([
				"(s.kind == 'ServiceAccount' && s.?namespace.orValue(request.namespace) in ['', request.namespace])",
				"(s.kind == 'Group' && s.name == 'system:serviceaccounts:' + request.namespace)",
				"(s.kind == 'User' && s.name.startsWith('system:serviceaccount:' + request.namespace + ':'))",
			], " || ")
			variables: [{
				name: "byHand"
				expression: "request.resource.resource == 'rolebindings' && " + strings.Join([
					"namespaceObject.metadata.?labels[?'\(PR.releasedLabel)'].orValue('') == 'true'",
					"!(oldObject.roleRef.kind == 'ClusterRole' && oldObject.roleRef.name in \(json.Marshal([DelegatedWrites.roles.writesContracts, B.seed.role])))",
					"oldObject.?subjects.orValue([]).exists(s, !(\(Subject)))",
				], " && ")
			}]
			validations: [
				{
					expression: "request.resource.resource != 'rolebindings' || (" + strings.Join([
						"(request.name in [\(Bindings)] || variables.byHand)",
						"namespaceObject.metadata.?labels[?'\(PR.namespaceLabel)'].orValue('') == request.namespace",
					], " && ") + ")"
					messageExpression: "'The platform broker may delete only the RoleBindings that give people access to a project root\\'s namespace, at its release, and one made by hand only once the namespace is labelled \(PR.releasedLabel)=true, and not RoleBinding ' + request.name + ' in namespace ' + request.namespace"
					reason:            "Forbidden"
				},
				{
					expression: "request.resource.resource != 'clusterroles' || (" + strings.Join([
						"request.name.startsWith('\(Identity[0])')",
						"request.name.endsWith('\(Identity[1])')",
						"oldObject.metadata.?labels[?'\(DelegatedWrites.identityLabel)'].orValue('') == 'true'",
					], " && ") + ")"
					messageExpression: "'The platform broker may delete only a project root\\'s writes identity grant at its release, and not ClusterRole ' + request.name"
					reason:            "Forbidden"
				},
			]
		}
	}
	ValidatingAdmissionPolicyBinding: (B.release): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			policyName: B.release
			validationActions: ["Deny"]
		}
	}

	// namespaceLabel holds the broker's patch of a Namespace to the one
	// label key adoptLabel, set to the namespace's own name or taken away,
	// and refuses any change of it on a namespace the platform keeps: a
	// reserved name or prefix, one Argo CD tracks, one a KRO instance owns,
	// a root's, or one with a label KRO may not write. A namespace made by
	// hand carries none of those. The broker marks one when an owner
	// confirmed the hand over and it holds the marker (B.adoptMarker), and
	// kro-child-guard then lets KRO take it over (components/kro).
	//
	// Beside the label it lets the broker write the annotations of what the
	// project's owners enabled and which hosts, paths and callers they approved
	// (ProjectRoot.enabledCapabilities, approvedHosts, approvedPaths and approvedAccess), of what is stopped (Stops)
	// and of the shares of its model budget (ModelShares), on the namespace of a project claimed in Git alone: one whose
	// holos.run/project label is its own name, and which no root made.
	ValidatingAdmissionPolicy: (B.namespaceLabel): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["namespaces", "namespaces/status", "namespaces/finalize"]
			}]
			matchConditions: [{name: "broker", expression: "request.userInfo.username == '\(B.username)'"}]
			let L = "object.metadata.?labels.orValue({})"
			let OL = "oldObject.metadata.?labels.orValue({})"
			let A = B.adoptLabel

			let AN = "object.metadata.?annotations.orValue({})"
			let OAN = "oldObject.metadata.?annotations.orValue({})"
			let CHOICES = json.Marshal([PR.enabledCapabilities.annotation, PR.enabledCapabilities.revisionAnnotation, PR.approvedHosts.annotation, if PR.approvedPaths.enabled {PR.approvedPaths.annotation}, if PR.approvedAccess.enabled {PR.approvedAccess.annotation}, if Stops.kept for K in [Stops.annotation, Stops.revisionAnnotation] {K}, if ModelShares.kept {ModelShares.annotation}])
			let CHOSEN = [if Stops.kept {"enabled, approved, stopped or shared out"}, "enabled or approved"][0]

			variables: [
				// changed is whether the request sets, changes or takes away
				// the label.
				{name: "changed", expression: "('\(A)' in \(L)) != ('\(A)' in \(OL)) || \(L)[?'\(A)'].orValue('') != \(OL)[?'\(A)'].orValue('')"},
				// git is whether the namespace is a project's that Git claims.
				{name: "git", expression: "request.operation == 'UPDATE' && \(OL)[?'holos.run/project'].orValue('') == request.name && !('\(PR.namespaceLabel)' in \(OL))"},
			]
			validations: [
				{
					expression:        "request.operation == 'UPDATE' && request.?subResource.orValue('') == ''"
					messageExpression: "'The platform broker may not ' + request.operation.lowerAscii() + ' Namespace ' + request.name + (request.?subResource.orValue('') != '' ? '/' + request.subResource : '') + ': it changes one label of a Namespace, or what the owners of a project claimed in Git \(CHOSEN), and nothing else'"
					reason:            "Forbidden"
				},
				{
					expression: strings.Join([
						"object.spec == oldObject.spec",
						"\(AN).all(k, k in \(CHOICES) || (k in \(OAN) && \(OAN)[k] == \(AN)[k]))",
						"\(OAN).all(k, k in \(CHOICES) || k in \(AN))",
						for F in ["finalizers", "ownerReferences"] {
							"object.metadata.?\(F).orValue([]) == oldObject.metadata.?\(F).orValue([])"
						},
						"\(L).all(k, k == '\(A)' || (k in \(OL) && \(OL)[k] == \(L)[k]))",
						"\(OL).all(k, k == '\(A)' || k in \(L))",
					], " && ")
					messageExpression: "'The platform broker may change only the label \(A) of Namespace ' + request.name + ', and what its owners \(CHOSEN), and nothing else of it'"
					reason:            "Forbidden"
				},
				{
					expression:        "variables.git || \(CHOICES).all(k, \(AN)[?k] == \(OAN)[?k])"
					messageExpression: "'The platform broker may not say what the owners of Namespace ' + request.name + ' \(CHOSEN): it is not the namespace of a project claimed in Git'"
					reason:            "Forbidden"
				},
				{
					expression:        "!('\(A)' in \(L)) || \(L)['\(A)'] == request.name"
					messageExpression: "'The platform broker may set the label \(A) of Namespace ' + request.name + ' to ' + request.name + ' alone, the namespace\\'s own name'"
					reason:            "Invalid"
				},
				// What the platform keeps, each with its own words, which
				// the broker reports to the person who asked.
				for M in [
					{
						held: [
							"request.name in \(json.Marshal(PR.reserved))",
							"\(json.Marshal(PR.prefixes)).exists(p, request.name.startsWith(p))",
						]
						why: "the platform reserves its name"
					},
					{
						held: ["oldObject.metadata.?annotations[?'\(B.argocdTracking)'].hasValue()"]
						why: "Argo CD tracks it"
					},
					{
						held: ["\(OL)[?'\(KRO.applysetLabel)'].hasValue()"]
						why: "a KRO instance owns it"
					},
					{
						held: ["\(OL)[?'\(PR.namespaceLabel)'].hasValue()"]
						why: "it is a project root\\'s"
					},
					{
						held: ["\(OL).exists(k, " + strings.Join(list.Concat([
							[for P in KRO.namespaceLabelPrefixes {"k.startsWith('\(P)')"}],
							[for K in KRO.namespaceLabels {"k == '\(K)'"}],
						]), " || ") + ")"]
						why: "it carries one of the labels \(strings.Join(list.Concat([[for P in KRO.namespaceLabelPrefixes {P + "*"}], KRO.namespaceLabels]), ", ")), which a project\\'s namespace may not have"
					},
				] {
					expression:        "!variables.changed || !(\(strings.Join(M.held, " || ")))"
					messageExpression: "'The platform broker may not mark Namespace ' + request.name + ' with \(A): \(M.why)'"
					reason:            "Forbidden"
				},
			]
		}
	}
	ValidatingAdmissionPolicyBinding: (B.namespaceLabel): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			policyName: B.namespaceLabel
			validationActions: ["Deny"]
		}
	}

	// adoptGuard lets the broker alone set, change or take away adoptLabel,
	// since KRO takes over a namespace that carries it: a person who may
	// create or label a Namespace may not mark it, whoever they are.
	ValidatingAdmissionPolicy: (B.adoptGuard): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: ["namespaces", "namespaces/status", "namespaces/finalize"]
			}]
			let A = B.adoptLabel
			matchConditions: [{
				name:       "changed"
				expression: "object.metadata.?labels[?'\(A)'] != (request.operation == 'CREATE' ? optional.none() : oldObject.metadata.?labels[?'\(A)'])"
			}]
			validations: [{
				expression:        "request.userInfo.username == '\(B.username)'"
				messageExpression: "'Only the platform broker may set, change or take away the label \(A) of Namespace ' + request.name + ': it marks a namespace made by hand that a project root takes over'"
				reason:            "Forbidden"
			}]
		}
	}
	ValidatingAdmissionPolicyBinding: (B.adoptGuard): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			policyName: B.adoptGuard
			validationActions: ["Deny"]
		}
	}

	// choicesGuard holds who sets, changes or takes away what a project's
	// owners enabled and which hosts, paths and callers they approved
	// (ProjectRoot.enabledCapabilities, approvedHosts, approvedPaths and approvedAccess), what is stopped in it
	// (Stops) and the shares of its model budget (ModelShares), on a Namespace: KRO,
	// from the root, on a root's own, and the broker, which namespaceLabel holds
	// to the namespace of a project claimed in Git. The site's owners are
	// refused too: they enable a capability for a project in its Capability,
	// and allow a host in outsideHosts and a path in programPaths and a caller in projectAccess, and stop an app in stops.projects, in Git.
	ValidatingAdmissionPolicy: (B.choicesGuard): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: ["namespaces", "namespaces/status", "namespaces/finalize"]
			}]
			let EC = PR.enabledCapabilities

			// REVISIONS are the broker's alone.
			let REVISIONS = [EC.revisionAnnotation, if Stops.kept {Stops.revisionAnnotation}]
			let Same = {
				key: string
				out: "object.metadata.?annotations[?'\(key)'] == (request.operation == 'CREATE' ? optional.none() : oldObject.metadata.?annotations[?'\(key)'])"
			}
			matchConditions: [{
				name: "changed"
				expression: "!(" + strings.Join([for K in [EC.annotation, EC.revisionAnnotation, PR.approvedHosts.annotation, if PR.approvedPaths.enabled {PR.approvedPaths.annotation}, if PR.approvedAccess.enabled {PR.approvedAccess.annotation}, if Stops.kept for K in [Stops.annotation, Stops.revisionAnnotation] {K}, if ModelShares.kept {ModelShares.annotation}] {(Same & {key: K}).out}], " && ") + ")"
			}]
			validations: [{
				expression: strings.Join([
					"request.userInfo.username == '\(B.username)'",
					"(request.userInfo.username == '\(KRO.admission.users.kro)' && object.metadata.?labels[?'\(PR.namespaceLabel)'].orValue('') == request.name && \(strings.Join([for K in REVISIONS {(Same & {key: K}).out}], " && ")))",
				], " || ")
				messageExpression: "'Only the platform broker, or KRO on the namespace of a project root, may set, change or take away what the owners of Namespace ' + request.name + ' \([if Stops.kept {"enabled, approved, stopped or shared out"}, "enabled or approved"][0]): an owner of the project enables a capability and approves a host\([if Stops.kept {", stops an app and shares out the model budget"}, ""][0]) in the Holos console, and a platform owner does it in Git'"
				reason:            "Forbidden"
			}]
		}
	}
	ValidatingAdmissionPolicyBinding: (B.choicesGuard): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		spec: {
			policyName: B.choicesGuard
			validationActions: ["Deny"]
		}
	}

	// The ClaimPolicy kind (HolosBroker.claimPolicy): one, named
	// CP.name, in the broker's namespace. Argo CD neither prunes nor
	// deletes the CRD, which would delete the policy with it.
	CustomResourceDefinition: (CP.crd): {
		metadata: annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
		spec: {
			group: CP.group
			scope: "Namespaced"
			names: {
				kind:     CP.kind
				listKind: "\(CP.kind)List"
				plural:   CP.plural
				singular: CP.singular
			}
			versions: [{
				name:    CP.version
				served:  true
				storage: true
				additionalPrinterColumns: [
					{name: "Domains", type: "string", jsonPath: ".spec.allowedDomains"},
					{name: "Per person", type: "integer", jsonPath: ".spec.maxProjectsPerPerson"},
					{name: "Projects", type: "integer", jsonPath: ".spec.maxProjects"},
					{name: "Hold", type: "string", jsonPath: ".spec.hold"},
				]
				schema: openAPIV3Schema: {
					type:        "object"
					description: "Who may claim a project on the cluster, and how many: the platform's claim policy, which the Holos platform broker enforces and reports to the console. One per cluster, named \(CP.name), in the broker's namespace."
					required: ["spec"]
					"x-kubernetes-validations": [{
						rule:    "self.metadata.name == '\(CP.name)'"
						message: "A cluster has one ClaimPolicy, named \(CP.name)."
					}]
					properties: {
						apiVersion: type: "string"
						kind: type:       "string"
						metadata: type:   "object"
						spec: {
							type: "object"
							properties: {
								allowedDomains: {
									type:        "array"
									description: "The email domains whose addresses may claim, in lower case. A domain matches only itself, not its subdomains."
									maxItems:    256
									items: {
										type:      "string"
										maxLength: 253
										pattern:   "^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"
									}
									"x-kubernetes-list-type": "set"
								}
								allowedEmails: {
									type:        "array"
									description: "The email addresses that may claim, in lower case, whatever their domain."
									maxItems:    1024
									items: {
										type:      "string"
										maxLength: 254
										pattern:   PR.emailPattern
									}
									"x-kubernetes-list-type": "set"
								}
								maxProjectsPerPerson: {
									type:        "integer"
									description: "The most projects one person may hold on the cluster, counted by the person who claimed each. 0 means no cap."
									minimum:     0
									default:     0
								}
								maxProjects: {
									type:        "integer"
									description: "The most projects the cluster may hold. 0 means no cap."
									minimum:     0
									default:     0
								}
								hold: {
									type:        "string"
									description: "How long a released project's namespace is kept before the broker deletes it, as a Go duration of hours, minutes and seconds, such as 720h. At least 1h."
									default:     "720h"
									maxLength:   32
									pattern:     "^([0-9]+h)?([0-9]+m)?([0-9]+s)?$"
									"x-kubernetes-validations": [{
										rule:    "duration(self) >= duration('1h')"
										message: "The hold is at least 1h, longer than a delegation record's lifetime and clock skew."
									}]
								}
							}
						}
					}
				}
			}]
		}
	}

	// The cluster's claim policy (Cluster.broker.claimPolicy), which the
	// platform team sets in git. The CRD is in the same sync, and Argo CD
	// applies a CRD before the other kinds.
	ClaimPolicy: (CP.name): {
		apiVersion: CP.apiVersion
		metadata: {
			namespace: NS
			labels:    B.labels
			annotations: "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"
		}
		spec: CP.spec
	}

	// Nothing reaches the broker's pods.
	NetworkPolicy: "default-deny-ingress": {
		metadata: {
			namespace: NS
			labels:    B.labels
		}
		spec: {
			podSelector: {}
			policyTypes: ["Ingress"]
		}
	}

	// Out, the broker reaches DNS through Cilium's proxy, so each name below
	// resolves to what it may reach; the console, where it enrolls and the
	// uplink, by name, on 443; the Kubernetes API; and the two Backends of
	// delegated writes on the authenticator's Gateway, each on its own port;
	// and, where the cluster takes the forms of the console, the forms'
	// Backend there and the Holos API (B.forms). Nothing else.
	CiliumNetworkPolicy: "\(B.name)-egress": {
		metadata: {
			namespace: NS
			labels:    B.labels
		}
		spec: {
			endpointSelector: matchLabels: DelegatedWrites.broker.labels
			egress: [
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace": "kube-system"
						"k8s-app":                         "kube-dns"
					}}]
					toPorts: [{
						ports: [{port: "53", protocol: "UDP"}, {port: "53", protocol: "TCP"}]
						rules: dns: [{matchPattern: "*"}]
					}]
				},
				{
					toFQDNs: [for N in list.Concat([[B.consoleHost], Cluster.broker.endpoints]) {matchName: N}]
					toPorts: [{ports: [{port: "443", protocol: "TCP"}]}]
				},
				{toEntities: ["kube-apiserver"]},
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace":        PA.namespace
						"gateway.networking.k8s.io/gateway-name": PA.gateway.name
					}}]
					toPorts: [{ports: [for W in [PA.delegatedWrites.writes, PA.delegatedWrites.firstWrite, if B.forms.enabled {PA.formChanges.writes}] {port: "\(W.port)", protocol: "TCP"}]}]
				},
				// The Holos API through the ingress gateway, by its TLS server
				// name alone. Cilium sends a connection to the gateway's load
				// balancer address from inside the cluster to the gateway's
				// pods, so a name's rule does not admit it.
				if B.forms.enabled {
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace":        IngressGateway.namespace
						"gateway.networking.k8s.io/gateway-name": IngressGateway.name
					}}]
					toPorts: [{
						ports: [{port: "443", protocol: "TCP"}]
						serverNames: [B.forms.host]
					}]
				},
			]
		}
	}

	// Its annotations say what git pins, which the broker compares its image
	// with after an emergency update (B.emergencyUpdate).
	StatefulSet: (B.name): {
		metadata: {
			namespace:   NS
			labels:      B.labels
			annotations: EU.annotations
		}
		spec: {
			// One broker per cluster: the cluster is one Machine Room site,
			// and its identity is on the one volume.
			replicas: 1
			// The broker serves nothing, so no Service of this name exists.
			serviceName:         B.name
			podManagementPolicy: "Parallel"
			selector: matchLabels: DelegatedWrites.broker.labels
			// The volume holds the site's identity. It goes when the broker
			// goes.
			persistentVolumeClaimRetentionPolicy: {
				whenDeleted: "Delete"
				whenScaled:  "Retain"
			}
			template: {
				metadata: labels: B.labels
				spec: {
					serviceAccountName:           B.name
					automountServiceAccountToken: true
					securityContext: {
						runAsNonRoot: true
						runAsUser:    65532
						runAsGroup:   65532
						// The volume is owned by this group, so the broker
						// can write it.
						fsGroup:             65532
						fsGroupChangePolicy: "OnRootMismatch"
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						name:  EU.container
						image: B.image
						env: [
							{name: "HOLOS_BROKER_CONFIG_DIR", value: B.configDir},
							{name: "HOLOS_BROKER_NAMESPACE", valueFrom: fieldRef: fieldPath: "metadata.namespace"},
							{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(B.ca)"},
							for K, V in B.site {name: K, value: V},
						]
						resources: {
							requests: {cpu: "10m", memory: "64Mi"}
							limits: memory: "512Mi"
						}
						securityContext: {
							allowPrivilegeEscalation: false
							readOnlyRootFilesystem:   true
							capabilities: drop: ["ALL"]
						}
						// One volume, mounted twice: Machine Room's
						// configuration directory, and its data directory.
						volumeMounts: [
							{name: "state", mountPath: B.configDir, subPath: "config"},
							{name: "state", mountPath: B.dataDir, subPath: "data"},
							{name: "tmp", mountPath: "/tmp"},
							{name: "ca", mountPath: B.ca, readOnly: true},
							if B.gitProjects.enabled {
								{name: "git-projects", mountPath: B.gitProjects.dir, readOnly: true}
							},
							if B.hostLists.enabled {
								{name: "host-lists", mountPath: B.hostLists.dir, readOnly: true}
							},
							if B.pathLists.enabled {
								{name: "path-lists", mountPath: B.pathLists.dir, readOnly: true}
							},
							if B.limits.enabled {
								{name: "limits", mountPath: B.limits.dir, readOnly: true}
							},
							if B.modelBudgets.enabled {
								{name: "model-budgets", mountPath: B.modelBudgets.dir, readOnly: true}
							},
							if Stops.enabled {
								{name: "stops", mountPath: Stops.list.dir, readOnly: true}
							},
							if B.deletes.enabled {
								{name: "deletes", mountPath: B.deletes.dir, readOnly: true}
							},
						]
					}]
					volumes: [
						{name: "tmp", emptyDir: {}},
						{name: "ca", configMap: {
							name: PrivateCA.bundle
							items: [{key: PrivateCA.bundleKey, path: "\(Cluster.name).crt"}]
						}},
						if B.gitProjects.enabled {
							{name: "git-projects", configMap: name: B.gitProjects.name}
						},
						if B.hostLists.enabled {
							{name: "host-lists", configMap: name: B.hostLists.name}
						},
						if B.pathLists.enabled {
							{name: "path-lists", configMap: name: B.pathLists.name}
						},
						if B.limits.enabled {
							{name: "limits", configMap: name: B.limits.name}
						},
						if B.modelBudgets.enabled {
							{name: "model-budgets", configMap: name: B.modelBudgets.name}
						},
						if Stops.enabled {
							{name: "stops", configMap: name: Stops.list.name}
						},
						if B.deletes.enabled {
							{name: "deletes", configMap: name: B.deletes.name}
						},
					]
				}
			}
			volumeClaimTemplates: [{
				metadata: {
					name:   "state"
					labels: B.labels
				}
				spec: {
					accessModes: ["ReadWriteOnce"]
					resources: requests: storage: "1Gi"
				}
			}]
		}
	}
}}).tasks
