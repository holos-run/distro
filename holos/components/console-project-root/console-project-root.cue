package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// console-project-root is the ResourceGraphDefinition of the ProjectRoot kind, the
// root of a console project (ProjectRoot, components/console-project-root.cue), from
// which KRO generates the kind's CRD and expands each root into the project's
// Namespace and what a ProjectClaim's namespace gets, and the admission
// policies of who writes a root, which names it may take, and who writes the
// ConfigMap project of the namespace it made.
//
// KRO's access to the kind, kro-crd-guard's admission of its CRD and
// kro-child-guard's hold on its children are the kro component's
// (components/kro). The two impersonators' constrained grants are here too
// (DelegatedWrites.roles): the first-write account may create a root as a
// person in the claimers group, and the writes account may act as a root's
// owners on the contract kinds in the root's namespace.
let R = ProjectRoot
let D = DelegatedWrites
let K = KRO
let U = K.admission.users
let PA = PlatformAuthenticator

// Name is the CEL of a root's name in a child's template, and Named a child's
// name, with the root's name for %s.
let Name = "${schema.metadata.name}"
let Named = {
	in:  string
	out: strings.Replace(in, "%s", Name, -1)
}

// Unreleased is the CEL of a root that is not released: a released root
// renders neither the RoleBindings that give people access (ProjectRoot.cut)
// nor the writes impersonator's identity grant of the project, which the
// platform broker deletes itself
// at the release (HolosBroker.release), and renders them again once a claim
// before deleteAt clears releasedAt.
let Unreleased = "${\(IsUnreleased)}"
let IsUnreleased = "schema.spec.?\(R.release.releasedAt).orValue('') == ''"

// NS is the CEL of the namespace the root made, by its child's id, so that
// KRO makes each namespaced child after the Namespace.
let NS = "${projectNamespace.metadata.name}"

// S is the project's part of the static sites' zone, by the root's name, on a
// cluster with static sites (ProjectRoot.sites).
let S = HolosAPI.staticSites.#Project & {name: Name}

// OwnerPath is the owner group's path, as a ProjectClaim's
// (#ProjectRoleGroupPath, collections.cue), and OwnerSubject the group as
// holos-authenticator forwards it (PlatformAuthenticator.#Group).
let OwnerPath = #ProjectRoleGroupPath & {project: Name, role: R.role}
let OwnerSubject = (PA.#Group & {claim: OwnerPath.claim}).out

// EditorSubject is the editor group, the same way.
let EditorSubject = (PA.#Group & {claim: (#ProjectRoleGroupPath & {project: Name, role: "editor"}).claim}).out

// KubectlSubjects are the groups with kubectl access on this cluster, sorted.
let KubectlSubjects = [EditorSubject, OwnerSubject, if ProjectViewer.enabled {ViewerSubject}]
let ViewerSubject = (PA.#Group & {claim: (#ProjectRoleGroupPath & {project: Name, role: "viewer"}).claim}).out

// Listed is the CEL of the emails a root's spec lists in the role of a list
// field, empty where it lists none.
let Listed = {
	list: string
	out:  "schema.spec.?\(list).orValue([])"
}

// KubectlUsers is the CEL of the people who reach the namespace with kubectl,
// the owners and the editors, and the viewers where ProjectViewer is on, as the
// authenticator names each.
let KubectlUsers = "(schema.spec.owners + \((Listed & {list: R.lists.editor}).out)\([if ProjectViewer.enabled {" + \((Listed & {list: R.lists.viewer}).out)"}, ""][0])).map(e, '\(PA.usernamePrefix)' + e)"

// Missing is the CEL of the members of one GroupMembership, by its child's
// id, who have no Keycloak user yet, by email: the ones holos-controller has
// not added to the group, while it says that it found no user for one of them
// in the membership as it is now.
let Missing = {
	id:  string
	out: "(\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'False' && c.reason == 'MemberNotFound' && c.?observedGeneration.orValue(0) == \(id).metadata.generation) ? \(id).spec.?members.orValue([]).map(m, m.email).filter(e, !\(id).?status.?managedMembers.orValue([]).exists(g, g.email == e)) : [])"
}

// The definition names owners as the authenticator names a person,
// oidc:<email>, which is the name only where the pinned authenticator has
// oidcNames (PlatformAuthenticator.oidcNames): before it a person is named by
// a username the root does not hold.
let Problems = [if R.sites.enabled && !PlatformController.atespaces.enabled {"the project root makes an Atespace on cluster \(Cluster.name), which has static sites, but its holos-controller \(PlatformController.version) reconciles none: pin 0.25.0 or later (PlatformController.atespaces)"}, if !PA.oidcNames.released {"the project root names an owner as \(PA.usernamePrefix)<email>, which holos-authenticator \(PA.version) on cluster \(Cluster.name) does not: pin 0.25.0 or later (components/console-project-root)"}]

holos: spec: tasks: {
	if len(Problems) > 0 {"definition-check": strings.Join(Problems, "; ")}
	if len(Problems) == 0 {(#ResourcesTasks & {resources: _Resources & _ProductionRules & _AppObjectRules}).tasks}
}

_Resources: #Resources & {
	ResourceGraphDefinition: (R.definition): {
		metadata: annotations: "argocd.argoproj.io/sync-wave": "1"
		spec: {
			schema: {
				apiVersion: R.version
				kind:       R.kind
				group:      R.group
				plural:     R.plural
				// Cluster-scoped, under exceptions 1 and 2 of the practice
				// of namespaced kinds (ProjectRoot, components/console-project-root.cue):
				// a root makes the Namespace of its own name.
				scope: "Cluster"
				// The project's name is the root's own, metadata.name, which
				// becomes the namespace's name and the segment of the owner
				// group's path: a second copy in the spec could disagree with
				// it. project-root-names holds it.
				spec: {
					owners: #"[]string | required=true minItems=1 maxItems=\#(R.maxOwners) description="The project's owners, by email in lower case, each once: the first is the person who created the root. Only the platform broker changes them.""#
					// The editors and the viewers (ProjectRoot.lists),
					// which only the platform broker writes, and none on
					// create. An email is in one of the three lists alone.
					(R.lists.editor): #"[]string | maxItems=\#(R.maxMembers) description="The project's editors, by email in lower case, each once, and none of them an owner or a viewer: set by the platform broker alone.""#
					(R.lists.viewer): #"[]string | maxItems=\#(R.maxMembers) description="The project's viewers, by email in lower case, each once, and none of them an owner or an editor: set by the platform broker alone.""#
					ownersRevision:   #"integer | default=0 minimum=0 description="The revision of owners, editors and viewers together, which only grows: the platform broker raises it with each change of any of them, and refuses a change of a lower one.""#
					// The project's name and description (ProjectRoot.details),
					// which only the platform broker writes, and none on
					// create. The Namespace carries both as annotations.
					(R.details.displayName.field): #"string | maxLength=\#(R.details.displayName.max) description="The project's name for people, one line: set by the platform broker alone, from the console.""#
					(R.details.description.field): #"string | maxLength=\#(R.details.description.max) description="What the project is for, in its owners' words: set by the platform broker alone, from the console.""#
					// What the project's owners enabled
					// (ProjectRoot.enabledCapabilities), which only the
					// platform broker writes, and none on create. The
					// Namespace carries it as an annotation.
					(R.enabledCapabilities.field): #"[]string | maxItems=\#(R.enabledCapabilities.max) description="The IDs of the capabilities that the project's owners enabled on this cluster, sorted, each once: set by the platform broker alone, from the console.""#
					// The hosts outside the cluster that the project's owners
					// approved (ProjectRoot.approvedHosts), which only the
					// platform broker writes, and none on create. The
					// Namespace carries them as an annotation.
					(R.approvedHosts.field): #"[]string | maxItems=\#(R.approvedHosts.max) description="The hosts outside the cluster that the project's owners approved, each for one app or agent as kind/name/host, sorted, each once: set by the platform broker alone, from the console.""#
					// The paths of its apps that the project's owners opened to
					// programs (ProjectRoot.approvedPaths), as the hosts are.
					if R.approvedPaths.enabled {(R.approvedPaths.field): #"[]string | maxItems=\#(R.approvedPaths.max) description="The paths of its apps that the project's owners opened to programs, each as kind/name/path, a space, the way that a caller proves who it is, and what the way needs, sorted, each once: set by the platform broker alone, from the console.""#}

					// The apps of other projects and the addresses that the
					// project's owners let in (ProjectRoot.approvedAccess), as the
					// hosts are.
					if R.approvedAccess.enabled {(R.approvedAccess.field): #"[]string | maxItems=\#(R.approvedAccess.max) description="The apps of other projects and the blocks of addresses that the project's owners let in, each as App/project/ServiceAccount/service, when it was approved, the methods and the paths, or as Addresses/block, sorted, each once: set by the platform broker alone, from the console.""#}

					// The limits that the project's owners raised
					// (ProjectRoot.limits), which only the platform broker
					// writes, and none on create.
					(R.limits.field): #"map[string]integer | description="The limits that the project's owners raised above the platform's default, each a whole number by its name in the ResourceQuota: millicores of requests.cpu, MiB of memory and storage, and a count of the others. The platform's maximum always wins. Set by the platform broker alone, from the console.""#
					// What is stopped in the project (Stops), which only the
					// platform broker writes, and none on create. The
					// Namespace carries it as an annotation.
					if Stops.kept {(Stops.field): #"[]string | maxItems=\#(Stops.max) description="What an owner of the project or the platform team stopped in the console, each as a JSON object with the kind and the name of what is stopped, by whom, when and why, sorted, each once: set by the platform broker alone, from the console.""#}
					if Stops.kept {(Stops.revisionField): #"integer | description="The console's counter of the change that the stops came from, which is ahead of ownersRevision when the cluster refused the rest of that change: set by the platform broker alone.""#}

					// The shares of the project's model budget (ModelShares), which
					// only the platform broker writes, and none on create. The
					// Namespace carries them as an annotation.
					if ModelShares.kept {(ModelShares.field): #"[]string | maxItems=\#(ModelShares.max) description="The shares of the project's daily model budget that its owners gave, each for one app or agent as kind/name/dollars, sorted by app, each app once: set by the platform broker alone, from the console.""#}

					// Where a production project comes from (Production), which
					// only the platform broker writes, once, and none on create.
					// The cluster's productionProjects win over it. The Namespace
					// carries it as an annotation.
					if Production.enabled {(Production.field): #"string | pattern="\#(Production.pattern)" description="Makes the project production: the repository, the branch and the path that it syncs from, with a space between them. Set once by the platform broker alone. Only the platform's Git repository ends it.""#}

					// The release fields (ProjectRoot.release), which only
					// the platform broker writes, and none on create.
					(R.release.releasedAt): #"string | pattern="\#(R.release.timePattern)" description="When the project was released, in UTC: set by the platform broker alone, and cleared when the project is claimed again before deleteAt.""#
					(R.release.releasedBy): #"string | pattern="\#(R.emailPattern)" description="Who released the project, by email: set by the platform broker alone, with releasedAt.""#
					(R.release.deleteAt):   #"string | pattern="\#(R.release.timePattern)" description="When the platform broker deletes the root, and KRO the namespace, in UTC: releasedAt and the hold the platform sets.""#
				}
				// pendingMembers (ProjectRoot.waiting) are the owners, editors and viewers
				// with no Keycloak user yet, by email, which the platform
				// broker reports to the console. It gates nothing.
				status: {
					namespace:   NS
					(R.waiting): "${\(strings.Join([for ROLE in R.roles {(Missing & {id: "\(ROLE)Membership"}).out}], " + "))}"
				}
				additionalPrinterColumns: [
					{name: "Owners", type: "string", jsonPath: ".spec.owners"},
					{name: "State", type: "string", jsonPath: ".status.state"},
					{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
				]
			}
			// No child has a readyWhen: KRO takes one as ready once it is
			// applied, so neither a GroupMembership whose owner has no
			// Keycloak user yet nor a Group the controller has not made
			// holds the root back.
			resources: [
				{
					id: "projectNamespace"
					template: {
						apiVersion: "v1"
						kind:       "Namespace"
						metadata: {
							name: Name
							// In the mesh, as a ProjectClaim's namespace is,
							// and labelled with the project's name, as a
							// ProjectClaim's.
							labels: Istio.ambient & {
								(R.namespaceLabel):  Name
								"holos.run/project": Name
								// Whether the root is released, which
								// project-root-released selects by.
								(R.releasedLabel): "${\(IsUnreleased) ? 'false' : 'true'}"
							}
							annotations: {
								// The project's name and description, for the
								// people and the agents that read the cluster,
								// and empty where the console holds none.
								for DETAIL in R.details {(DETAIL.annotation): "${schema.spec.?\(DETAIL.field).orValue('')}"}

								// What its owners enabled, for holos-api and
								// the admission rules of the capabilities.
								(R.enabledCapabilities.annotation): "${schema.spec.?\(R.enabledCapabilities.field).orValue([]).join(',')}"

								// The hosts its owners approved, for the policy
								// outside-hosts.
								(R.approvedHosts.annotation): "${schema.spec.?\(R.approvedHosts.field).orValue([]).join(',')}"

								// The paths its owners opened to programs, for
								// the gate of the workloads.
								if R.approvedPaths.enabled {(R.approvedPaths.annotation): "${schema.spec.?\(R.approvedPaths.field).orValue([]).join(',')}"}

								// Who its owners let in, for capabilities-access.
								if R.approvedAccess.enabled {(R.approvedAccess.annotation): "${schema.spec.?\(R.approvedAccess.field).orValue([]).join(',')}"}

								// What is stopped in it, as one JSON array, for the
								// controllers that run its apps and agents.
								if Stops.kept {
									let Stopped = "schema.spec.?\(Stops.field).orValue([])"
									(Stops.annotation): "${size(\(Stopped)) == 0 ? '' : '[' + \(Stopped).join(',') + ']'}"
								}

								// The shares of its model budget, for
								// capabilities-controller.
								if ModelShares.kept {
									(ModelShares.annotation): "${schema.spec.?\(ModelShares.field).orValue([]).join(',')}"
								}

								// What makes it production (Production): what Git
								// says, or else the root. Empty for one that is not.
								if Production.enabled {
									let InGit = {for N, P in Cluster.productionProjects {(N): [if P.repository == _|_ {""}, (Production.#Request & {in: P}).out][0]}}
									let Asked = "schema.spec.?\(Production.field).orValue('')"
									(Production.annotation): [if len(InGit) == 0 {"${\(Asked)}"}, "${\(json.Marshal(InGit))[?schema.metadata.name].orValue(\(Asked))}"][0]
								}

								// Before the atespace on the way down: a
								// deleted StaticSite holds the Namespace until
								// holos-api has deleted its actor, which it
								// may do only as an editor of the atespace.
								if R.sites.enabled {"\(R.orderAnnotation)atespace": "${atespace.metadata.name}"}
							}
						}
					}
				},
				{
					id: "ownerGroup"
					template: {
						apiVersion: "keycloak.holos.run/v1alpha1"
						kind:       "Group"
						metadata: {
							name: (Named & {in: R.names.group}).out
							namespace: NS
							// After the grant, which lets it name the realm's
							// Instance, and removed before it, once its
							// finalizer has run, as the Claim's.
							annotations: "\(R.orderAnnotation)referenceGrant": "${referenceGrant.metadata.name}"
						}
						spec: {
							path:        OwnerPath.path
							instanceRef: PlatformController.instance
						}
					}
				},
				// The editor and the viewer groups, as a ProjectClaim's: made
				// whether or not the root lists anyone in the role.
				for ROLE in R.roles if ROLE != R.role {
					id: "\(ROLE)Group"
					template: {
						apiVersion: "keycloak.holos.run/v1alpha1"
						kind:       "Group"
						metadata: {
							name: (Named & {in: R.names.groups[ROLE]}).out
							namespace: NS
							annotations: "\(R.orderAnnotation)referenceGrant": "${referenceGrant.metadata.name}"
						}
						spec: {
							path: (#ProjectRoleGroupPath & {project: Name, role: ROLE}).path
							instanceRef: PlatformController.instance
						}
					}
				},
				{
					// Each owner a member of the owner group, by email, which
					// holos-controller finds the user by. An owner with no
					// Keycloak user reports MemberNotFound on this object
					// alone.
					id: "ownerMembership"
					template: {
						apiVersion: "keycloak.holos.run/v1alpha1"
						kind:       "GroupMembership"
						metadata: {
							name: (Named & {in: R.names.group}).out
							namespace: NS
							// After the grant, which lets it name the realm's
							// Instance, and removed before it, once its
							// finalizer has run, as the Claim's.
							annotations: "\(R.orderAnnotation)referenceGrant": "${referenceGrant.metadata.name}"
						}
						spec: {
							instanceRef: PlatformController.instance
							groupRef: name: "${ownerGroup.metadata.name}"
							members: "${schema.spec.owners.map(e, {'email': e})}"
						}
					}
				},
				// The editors and the viewers, members of theirs in the same
				// way. A role the root lists nobody in has a membership of no
				// member, so the last one removed leaves the group by an update
				// of the membership, never by KRO's prune of it.
				for ROLE in R.roles if ROLE != R.role {
					id: "\(ROLE)Membership"
					template: {
						apiVersion: "keycloak.holos.run/v1alpha1"
						kind:       "GroupMembership"
						metadata: {
							name: (Named & {in: R.names.groups[ROLE]}).out
							namespace: NS
							annotations: "\(R.orderAnnotation)referenceGrant": "${referenceGrant.metadata.name}"
						}
						spec: {
							instanceRef: PlatformController.instance
							groupRef: name: "${\(ROLE)Group.metadata.name}"
							members: "${\((Listed & {list: R.lists[ROLE]}).out).map(e, {'email': e})}"
						}
					}
				},
				{
					// The Group and the GroupMembership name the realm's
					// Instance in keycloak, which holos-controller allows only
					// with a grant there, from these kinds in the root's
					// namespace to that one Instance.
					id: "referenceGrant"
					template: {
						apiVersion: "security.holos.run/v1alpha1"
						kind:       "ReferenceGrant"
						metadata: {
							name: (Named & {in: R.names.referenceGrant}).out
							namespace: PlatformController.instance.namespace
						}
						spec: {
							from: [for KIND in ["Group", "GroupMembership"] {
								group:     "keycloak.holos.run"
								kind:      KIND
								namespace: NS
							}]
							to: [{
								group: "keycloak.holos.run"
								kind:  "Instance"
								name:  PlatformController.instance.name
							}]
						}
					}
				},
				{
					// The owners' access to the namespace, and to no other:
					// the owner group bound to admin, as a ProjectClaim's,
					// while the root is not released.
					id: "ownerBinding"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: R.names.roleBinding}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     "admin"
						}
						subjects: [{
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name:     OwnerSubject
						}]
					}
				},
				// The project's groups' rights in the Holos API
				// (ProjectRoot.apiBindings), as a ProjectClaim's: verbs on
				// the API's virtual subresources and on the records it
				// writes as the person, and on nothing else. The server
				// keeps a live project's groups from a token
				// (HolosAPI.oidc.projectGroups). While the root is not
				// released.
				if HolosAPI.enabled for ROLE, B in R.apiBindings {
					id: "\(ROLE)APIBinding"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: B.name}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     B.clusterRole
						}
						subjects: [{
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name: (PA.#Group & {claim: (#ProjectRoleGroupPath & {project: Name, role: ROLE}).claim}).out
						}]
					}
				},
				// Their rights to read the project's telemetry (TelemetryReader),
				// as a ProjectClaim's. While the root is not released.
				if TelemetryReader.enabled for ROLE, B in TelemetryReader.bindings {
					id: "\(ROLE)TelemetryBinding"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: B.name}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     B.clusterRole
						}
						subjects: [{
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name: (PA.#Group & {claim: (#ProjectRoleGroupPath & {project: Name, role: ROLE}).claim}).out
						}]
					}
				},
				{
					// The editors' access to the namespace, as a
					// ProjectClaim's: the editor group bound to edit, which
					// writes the namespace's workloads and nothing of its
					// RBAC, its quota or the Namespace, while the root is not
					// released.
					id: "editorBinding"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: R.names.editorBinding}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     R.editorRole
						}
						subjects: [{
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name:     EditorSubject
						}]
					}
				},
				if ProjectViewer.enabled {
					// The viewers' read of the namespace, as a ProjectClaim's
					// (ProjectViewer), while the root is not released.
					id: "viewerBinding"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: R.names.viewerBinding}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     ProjectViewer.role
						}
						subjects: [{
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name:     ViewerSubject
						}]
					}
				},
				{
					// The project's ConfigMap, as a ProjectClaim's: the
					// owners, one email a line, which the pairing policy
					// reads, and the editors and the viewers, empty where the
					// root lists none. Only KRO writes it (project-root-configmap-guard).
					id: "projectConfigMap"
					template: {
						apiVersion: "v1"
						kind:       "ConfigMap"
						metadata: {
							name:      R.configMap
							namespace: NS
						}
						data: {
							name:   Name
							owners: "${schema.spec.owners.join('\\n')}"
							for ROLE in R.roles if ROLE != R.role {
								(R.lists[ROLE]): "${\((Listed & {list: R.lists[ROLE]}).out).join('\\n')}"
							}
							ownerGroup:     OwnerPath.claim
							ownersRevision: "${string(schema.spec.ownersRevision)}"
						}
					}
				},
				{
					// The namespace's quota, of the cluster's default figures
					// for a claim, or the ones its owners raised in the
					// console (ProjectRoot.quota), each written as the API
					// server writes it back. The owners hold admin, which
					// reads it and does not change it.
					id: "resourceQuota"
					template: {
						apiVersion: "v1"
						kind:       "ResourceQuota"
						metadata: {
							name:      R.names.quota
							namespace: NS
							annotations: {
								"holos.run/description":  "The quota of project \(Name) on cluster \(Cluster.name): the platform's default (claimQuota.default, clusters.cue), or what the project's owners raised it to. The figures have room for one restore of a database on top, which nothing else may use (holos.run/restore-room).\(Capabilities.access.waypoint.roomSays)"
								"holos.run/ask":          "An owner of the project raises a limit on the project's page in the Holos console, or with Claude, up to \(strings.Join([for FIGURE, MAX in Cluster.claimQuota.max {"\(FIGURE) \(MAX)"}], ", ")). For more, ask the owners of site \(Cluster.site.name): \(strings.Join([for E, _ in Cluster.site.owners {E}], ", "))."
								"holos.run/restore-room": R.quota.room
								if Capabilities.access.waypoint.enabled {
									(Capabilities.access.waypoint.roomAnnotation): R.quota.waypointRoom
								}

								// After the LimitRange, so no pod is admitted
								// under the quota without its defaults.
								"\(R.orderAnnotation)limitRange": "${limitRange.metadata.name}"
							}
						}
						spec: hard: R.quota.hard
					}
				},
				{
					// The container defaults that let a pod with no requests
					// in under the quota, as a ProjectClaim's, made before
					// the quota.
					id: "limitRange"
					template: {
						apiVersion: "v1"
						kind:       "LimitRange"
						metadata: {
							name:      R.names.limitRange
							namespace: NS
							annotations: {
								"holos.run/description": "The platform's defaults for a container in project \(Name) that states no requests or no memory limit (claimQuota.containerDefaults, clusters.cue)."
							}
						}
						spec: limits: [{
							type: "Container"
							defaultRequest: {
								cpu: (#QuotaQuantity & {figure: "requests.cpu", in: R.quota.containerDefaults.request.cpu}).canonical
								memory: (#QuotaQuantity & {figure: "requests.memory", in: R.quota.containerDefaults.request.memory}).canonical
							}
							default: memory: (#QuotaQuantity & {figure: "limits.memory", in: R.quota.containerDefaults.limit.memory}).canonical
						}]
					}
				},
				{
					// Who may reach the project's databases: the project
					// and the platform's services that a database needs, as in
					// a ProjectClaim's namespace.
					id: "databaseCallers"
					template: {
						apiVersion: "security.istio.io/v1"
						kind:       "AuthorizationPolicy"
						metadata: {
							name:      R.names.databaseCallers
							namespace: NS
						}
						spec: (ProjectCallers.databases.#Spec & {namespace: NS}).out
					}
				},
				{
					// The project is closed to every other namespace, as a
					// ProjectClaim's, unless the cluster still watches who
					// calls it (#Cluster.watchedProjects).
					id: "otherProjects"
					if len(Cluster.watchedProjects) > 0 {
						includeWhen: ["${!(schema.metadata.name in \(json.Marshal(Cluster.watchedProjects)))}"]
					}
					template: {
						apiVersion: "security.istio.io/v1"
						kind:       "AuthorizationPolicy"
						metadata: {
							name:      R.names.otherProjects
							namespace: NS
						}
						spec: (ProjectCallers.others.#Spec & {namespace: NS}).out
					}
				},
				{
					// The owner and the editor group, as the kubectl Backend
					// forwards them: a ProjectClaim's GroupGrant. The viewer
					// group is one of them only where the cluster gives
					// viewers kubectl (ProjectViewer). It is in the authenticator's namespace, where
					// the Backend is.
					id: "kubectlGroupGrant"
					template: {
						apiVersion: "authenticator.holos.run/v1alpha1"
						kind:       "GroupGrant"
						metadata: {
							name: (Named & {in: R.names.kubectlGroupGrant}).out
							namespace: PA.namespace
							// After the Namespace and the impersonator's
							// identity role, and removed before them: the API
							// server refuses every request of a person whose
							// forwarded group the impersonator may not
							// impersonate.
							annotations: {
								"\(R.orderAnnotation)projectNamespace": NS
								"\(R.orderAnnotation)kubectlIdentity":  "${kubectlIdentity.metadata.name}"
							}
						}
						spec: {
							backendRef: name: PA.backend
							groups: KubectlSubjects
						}
					}
				},
				{
					// The kubectl impersonator's identity grant for this
					// project, as a ProjectClaim's impersonator ClusterRole:
					// the classic verb, which the kubectl Backend uses, on
					// each owner and editor, and each viewer where ProjectViewer
					// is on, and on their groups, by name. It binds
					// nothing itself: its label aggregates it into
					// ProjectRoot.kubectl.role, which is bound to that
					// impersonator, so KRO needs no bind on it.
					id: "kubectlIdentity"
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "ClusterRole"
						metadata: {
							name: (Named & {in: R.names.kubectlIdentity}).out
							labels: (R.kubectl.label): "true"
						}
						rules: [
							{
								apiGroups: [""]
								resources: ["users"]
								verbs: ["impersonate"]
								resourceNames: "${\(KubectlUsers)}"
							},
							{
								apiGroups: [""]
								resources: ["groups"]
								verbs: ["impersonate"]
								resourceNames: KubectlSubjects
							},
						]
					}
				},
				{
					// The writes impersonator's identity grant for this
					// project (Delegated_Writes, section 5): it may name each
					// owner, the project's owner group and the extras the
					// writes Backend sends, under constrained impersonation,
					// never the classic verb. It binds nothing itself: its
					// label aggregates it into the writes account's identity
					// role (DelegatedWrites.roles.writesIdentity), which is
					// bound to that account, so KRO needs no bind on it.
					// Not while the root is released.
					id: "writesIdentity"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "ClusterRole"
						metadata: {
							name: (Named & {in: R.names.identityRole}).out
							labels: (D.identityLabel): "true"
						}
						rules: [
							{
								apiGroups: ["authentication.k8s.io"]
								resources: ["users"]
								verbs: ["impersonate:user-info"]
								resourceNames: "${schema.spec.owners.map(e, '\(PA.usernamePrefix)' + e)}"
							},
							{
								apiGroups: ["authentication.k8s.io"]
								resources: ["groups"]
								verbs: ["impersonate:user-info"]
								resourceNames: [OwnerSubject]
							},
							{
								apiGroups: ["authentication.k8s.io"]
								resources: [for X in D.extras {"userextras/\(X)"}]
								verbs: ["impersonate:user-info"]
							},
						]
					}
				},
				{
					// The owner group, as the delegated writes' Backend
					// forwards it: its allowlist holds no project's group of
					// its own, so the root grants its owner group alone
					// (kro-groupgrants holds the name and the group). It is
					// in the authenticator's namespace, where the Backend is.
					id: "writesGroupGrant"
					template: {
						apiVersion: "authenticator.holos.run/v1alpha1"
						kind:       "GroupGrant"
						metadata: {
							name: (Named & {in: R.names.groupGrant}).out
							namespace: PA.namespace
							// After the Namespace, and removed before it.
							annotations: "\(R.orderAnnotation)projectNamespace": NS
						}
						spec: {
							backendRef: name: PA.delegatedWrites.writes.backend
							groups: [OwnerSubject]
						}
					}
				},
				{
					// The writes impersonator's action grant in this
					// project's namespace, and in no other: the constrained
					// verbs on the contract kinds
					// (DelegatedWrites.roles.writesContracts), bound to the
					// writes account. KRO holds bind on that role by name
					// (KRO.bindable).
					id: "writesBinding"
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: R.names.writesBinding}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     D.roles.writesContracts
						}
						subjects: [{
							kind:      "ServiceAccount"
							name:      PA.delegatedWrites.writes.impersonator
							namespace: PA.namespace
						}]
					}
				},
				// On a cluster that names holos-broker, the RoleBinding of the
				// broker's seeding role to the broker, in the namespace
				// alone: the project agent's provisioning Secret, which the
				// broker writes by server-side apply when it seeds the
				// project (Platform_Broker_Agent interview Q6). KRO holds bind
				// on the role by name (KRO.bindable).
				if HolosBroker.enabled {
					id: "seedBinding"
					template: {
						apiVersion: "rbac.authorization.k8s.io/v1"
						kind:       "RoleBinding"
						metadata: {
							name: (Named & {in: R.names.seedBinding}).out
							namespace: NS
						}
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     HolosBroker.seed.role
						}
						subjects: [{
							kind:      "ServiceAccount"
							name:      HolosBroker.name
							namespace: HolosBroker.namespace
						}]
					}
				},
				{
					// The project in Argo CD (ProjectRoot.git), which an
					// Application of the owners' in this namespace names: this
					// namespace and the kinds marked for git. It has no
					// sourceRepos, and so allows none: capabilities-repositories
					// writes the addresses of the repositories that the project
					// connected, and KRO leaves a field alone that it does not
					// render. While the root is not released: without it Argo CD
					// syncs nothing of theirs.
					id: "appProject"
					includeWhen: [Unreleased]
					template: {
						apiVersion: "argoproj.io/v1alpha1"
						kind:       "AppProject"
						metadata: {
							name: (Named & {in: R.names.appProject}).out
							namespace: ArgoCD.namespace
							// After the Namespace, and removed before it.
							annotations: "\(R.orderAnnotation)projectNamespace": NS
						}
						spec: {
							description: "What the owners of the project \(Name) sync from its connected repositories"
							sourceNamespaces: [NS]
							destinations: [{
								server:    "https://kubernetes.default.svc"
								namespace: NS
							}]
							namespaceResourceWhitelist: R.git.whitelist
						}
					}
				},
				// On a cluster with static sites, what a site's actor needs
				// (ProjectRoot.sites), as a ProjectClaim's
				// (components/project/claim.cue).
				if R.sites.enabled {
					// The atespace of the project's name, which holos-api
					// makes the sites' actors in. It adopts none, so a root
					// named for an atespace that something else made is a
					// Conflict on this object, and it is deleted with the
					// root, as an App's is.
					id: "atespace"
					template: {
						apiVersion: "substrate.holos.run/v1alpha1"
						kind:       "Atespace"
						metadata: {
							name:      Name
							namespace: PlatformController.atespaces.namespace
						}
						spec: {
							owners: [for O in R.sites.owners {(Named & {in: O}).out}]
							editors:        R.sites.editors
							deletionPolicy: "Delete"
						}
					}
				},
				if R.sites.enabled {
					// The wildcard of the project's part of the zone, which
					// the static policy ProjectRoot.sites.certificatePolicy
					// approves.
					id: "sitesCertificate"
					template: {
						apiVersion: "cert-manager.io/v1"
						kind:       "Certificate"
						metadata: {
							name:      S.resource
							namespace: IngressGateway.namespace
							annotations: "\(R.orderAnnotation)projectNamespace": NS
						}
						spec: S.certificate & {dnsNames: [S.hostname]}
					}
				},
				if R.sites.enabled {
					// The listener that serves it, which admits the routes of
					// holos-api's namespace alone.
					id: "sitesListener"
					template: {
						apiVersion: "gateway.networking.k8s.io/v1"
						kind:       "ListenerSet"
						metadata: {
							name:      S.resource
							namespace: IngressGateway.namespace
							annotations: "\(R.orderAnnotation)sitesCertificate": "${sitesCertificate.metadata.name}"
						}
						spec: {
							parentRef: {
								group: "gateway.networking.k8s.io"
								kind:  "Gateway"
								name:  IngressGateway.name
							}
							listeners: [S.listener]
						}
					}
				},
				if R.sites.enabled {
					// The route of every host of it to holos-api's actor
					// plane, where the gate answers. holos-api finds the
					// projects that have static sites by its label.
					id: "sitesRoute"
					template: {
						apiVersion: "gateway.networking.k8s.io/v1"
						kind:       "HTTPRoute"
						metadata: {
							name:      S.route.name
							namespace: HolosAPI.staticSites.by.namespace
							labels:    S.route.labels
							annotations: "\(R.orderAnnotation)sitesListener": "${sitesListener.metadata.name}"
						}
						spec: {
							parentRefs: [S.parentRef]
							hostnames: [S.hostname]
							rules: [{backendRefs: [{name: HolosAPI.staticSites.by.service, port: 80}]}]
						}
					}
				},
			]
		}
	}

	// The approval of every root's wildcard of the static sites' zone
	// (ProjectRoot.sites.certificatePolicy): exactly *.<project>.<zone>, from
	// the private CA, for a Certificate in the ingress Gateway's namespace,
	// where only Argo CD and KRO write one, and KRO only a root's own
	// (kro-child-guard).
	if R.sites.enabled {
		let Policy = R.sites.certificatePolicy
		let Zone = HolosAPI.staticSites.zone.domain
		CertificateRequestPolicy: (Policy): spec: {
			allowed: {
				dnsNames: {
					required: true
					values: ["*.*.\(Zone)"]
					validations: [{
						// A pattern's * matches any string, dots and all.
						rule:    "self.matches('^[*][.][a-z0-9]+(-[a-z0-9]+)*[.]\(strings.Replace(Zone, ".", "[.]", -1))$')"
						message: "must be the wildcard of one project's static sites, *.<project>.\(Zone)"
					}]
				}
				isCA: false
			}
			selector: {
				issuerRef: PrivateCA.issuerRef
				namespace: matchNames: [IngressGateway.namespace]
			}
		}
		ClusterRole: "approver-policy:\(Policy)": rules: [{
			apiGroups: ["policy.cert-manager.io"]
			resources: ["certificaterequestpolicies"]
			verbs: ["use"]
			resourceNames: [Policy]
		}]
		ClusterRoleBinding: "approver-policy:\(Policy)": {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     "approver-policy:\(Policy)"
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      PrivateCA.certManager.name
				namespace: PrivateCA.certManager.namespace
			}]
		}
	}

	// The two impersonators' constrained grants
	// (constrained-grants-for-the-two-impersonators, Delegated_Writes section
	// 5, Platform_Broker interview Q17). Neither account holds the classic
	// verb impersonate anywhere: the API server tries it last, and a caller
	// that holds it is not limited in what it does as the person. The two
	// are separate accounts because RBAC unions grants, and the identity and
	// the action checks are separate authorizer calls: one account that may
	// name any person beside the per-project grants could act as anyone in
	// every project.
	//
	// The kubectl impersonator's grant on every root's owners and owner
	// group: each root's kubectl identity role, by aggregation
	// (ProjectRoot.kubectl), bound to the impersonator. With no root it
	// grants nothing. Neither aggregated role renders rules: the
	// aggregation controller writes them, and a rendered empty list is a
	// difference Argo CD sees once the first root exists, which leaves the
	// Application out of sync and holds back every promotion behind it.
	ClusterRole: (R.kubectl.role): {
		aggregationRule: clusterRoleSelectors: [{matchLabels: (R.kubectl.label): "true"}]
	}
	ClusterRoleBinding: (R.kubectl.role): {
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     R.kubectl.role
		}
		subjects: [{
			kind:      "ServiceAccount"
			name:      PA.impersonator
			namespace: PA.namespace
		}]
	}

	// The writes account's identity: every root's identity role, by
	// aggregation.
	ClusterRole: (D.roles.writesIdentity): {
		aggregationRule: clusterRoleSelectors: [{matchLabels: (D.identityLabel): "true"}]
	}
	ClusterRoleBinding: (D.roles.writesIdentity): {
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     D.roles.writesIdentity
		}
		subjects: [{
			kind:      "ServiceAccount"
			name:      PA.delegatedWrites.writes.impersonator
			namespace: PA.namespace
		}]
	}

	// The writes account's action: the constrained verbs on each contract
	// kind, which binds nobody here. Each root binds it in its own
	// namespace (ProjectRoot.names.writesBinding). With no contract kind on
	// the cluster it grants nothing.
	ClusterRole: (D.roles.writesContracts): rules: [for C in Contracts {
		apiGroups: [C.group]
		resources: [C.resource]
		verbs: [for V in D.verbs {"impersonate-on:user-info:\(V)"}]
	}]

	// The first-write account: any user, the claimers group alone and the
	// extras the Backend sends, and only the creation of a root.
	ClusterRole: (D.roles.firstWrite): rules: [
		{
			apiGroups: ["authentication.k8s.io"]
			resources: ["users"]
			verbs: ["impersonate:user-info"]
		},
		{
			apiGroups: ["authentication.k8s.io"]
			resources: ["groups"]
			verbs: ["impersonate:user-info"]
			resourceNames: [D.claimers]
		},
		{
			apiGroups: ["authentication.k8s.io"]
			resources: [for X in D.extras {"userextras/\(X)"}]
			verbs: ["impersonate:user-info"]
		},
		{
			apiGroups: [R.group]
			resources: [R.plural]
			verbs: ["impersonate-on:user-info:create"]
		},
	]
	ClusterRoleBinding: (D.roles.firstWrite): {
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     D.roles.firstWrite
		}
		subjects: [{
			kind:      "ServiceAccount"
			name:      PA.delegatedWrites.firstWrite.impersonator
			namespace: PA.namespace
		}]
	}

	// The person a first write names is authorized as themselves, in the
	// claimers group: they may create a root, which project-root-writers
	// holds to one whose first owner they are, and nothing else.
	ClusterRole: (D.roles.claimer): rules: [{
		apiGroups: [R.group]
		resources: [R.plural]
		verbs: ["create"]
	}]
	ClusterRoleBinding: (D.roles.claimer): {
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     D.roles.claimer
		}
		subjects: [{
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "Group"
			name:     D.claimers
		}]
	}

	// The platform broker applies an owner-change record to a root as
	// itself: it reads the root, and patches its owners, editors, viewers and ownersRevision,
	// the record's generation, which project-root-writers lets it raise and
	// nothing else. It patches the release fields when the project is
	// released, and deletes the root once the hold ended. Where the cluster
	// has no constrained impersonation, the broker also creates a root as
	// itself, for the person it records on it (ProjectRoot.fallback). These
	// are the broker's rights on roots (HolosBroker,
	// components/holos-broker.cue), which rendertest's TestHolosBrokerRBAC
	// holds to its golden list.
	ClusterRole: (D.roles.brokerOwners): rules: [{
		apiGroups: [R.group]
		resources: [R.plural]
		verbs: ["get", "list", "watch", "patch", "delete", if R.fallback {"create"}]
	}]
	ClusterRoleBinding: (D.roles.brokerOwners): {
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     D.roles.brokerOwners
		}
		subjects: [{
			kind:      "ServiceAccount"
			name:      D.broker.name
			namespace: D.broker.namespace
		}]
	}

	// project-root-writers holds who writes a root (Delegated_Writes,
	// sections 5 and 7):
	//
	//   - only a person impersonated in the claimers group, by the
	//     first-write Backend, creates one, and names themselves its first
	//     owner;
	//   - only the platform broker, as itself, changes its owners, editors,
	//     viewers and ownersRevision, its name and description
	//     (ProjectRoot.details), what its owners enabled
	//     (ProjectRoot.enabledCapabilities), the hosts they approved
	//     (ProjectRoot.approvedHosts), the paths they opened
	//     (ProjectRoot.approvedPaths), who they let in
	//     (ProjectRoot.approvedAccess), the limits they raised
	//     (ProjectRoot.limits), what is stopped in it (Stops.field), the
	//     shares of its model budget (ModelShares.field), what makes it production, once (Production.field), and its release fields
	//     (ProjectRoot.release), and nothing else of it; ownersRevision never
	//     goes down, and goes up with every change of the three lists; an
	//     email is in one of the lists, once; releasedAt and deleteAt are set
	//     together, deleteAt after releasedAt, and releasedBy only with
	//     them;
	//   - KRO changes its own keys and finalizers and writes its status, and
	//     the garbage collector its finalizers;
	//   - only the broker and the site's owners delete one, which deletes its
	//     namespace, and only they take its finalizers, owner references,
	//     labels and annotations away, to recover one that is stuck;
	//   - a root is created at ownersRevision 0, with no editor or viewer, no
	//     name or description, no enabled capability, no approved host, path or caller, no
	//     raised limit, no stop, no model share, no release field, no finalizer, no owner reference and none of KRO's
	//     labels or
	//     annotations.
	ValidatingAdmissionPolicy: (R.policies.writers): spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: [R.group]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: [R.plural, "\(R.plural)/status"]
		}]
		let Owners = "object.spec.?owners.orValue([])"

		// All and OldAll are the three lists of members, in the order of
		// ProjectRoot.roles.
		let All = "[" + strings.Join([for ROLE in R.roles {"object.spec.?\(R.lists[ROLE]).orValue([])"}], ", ") + "]"
		let OldAll = "[" + strings.Join([for ROLE in R.roles {"oldObject.spec.?\(R.lists[ROLE]).orValue([])"}], ", ") + "]"
		let Others = [for ROLE in R.roles if ROLE != R.role {R.lists[ROLE]}, for DETAIL in R.details {DETAIL.field}, R.enabledCapabilities.field, R.approvedHosts.field, if R.approvedPaths.enabled {R.approvedPaths.field}, if R.approvedAccess.enabled {R.approvedAccess.field}, R.limits.field, if Stops.kept {Stops.field}, if Stops.kept {Stops.revisionField}, if ModelShares.kept {ModelShares.field}, if Production.enabled {Production.field}]
		let Rev = "object.spec.?ownersRevision.orValue(0)"
		let OldRev = "oldObject.spec.?ownersRevision.orValue(0)"
		let RA = R.release.releasedAt
		let RB = R.release.releasedBy
		let DA = R.release.deleteAt
		let Release = [RA, RB, DA]
		variables: list.Concat([[
			{name: "user", expression: "request.userInfo.username"},
			{name: "groups", expression: "request.userInfo.?groups.orValue([])"},
			{name: "status", expression: "request.?subResource.orValue('') == 'status'"},
			{name: "what", expression: "'\(R.kind) ' + request.name"},
			{name: "broker", expression: "variables.user == '\(D.broker.username)'"},
			// members are the emails of the owners, the editors and the
			// viewers, in one list, of the root as written.
			{name: "members", expression: "request.operation == 'DELETE' ? [] : " + strings.Join([for ROLE in R.roles {"object.spec.?\(R.lists[ROLE]).orValue([])"}], " + ")},
			// fallback is whether the broker may create a root as itself
			// (ProjectRoot.fallback), and createdFor the person a root names
			// it was created for.
			{name: "fallback", expression: "\(R.fallback)"},
			{name: "createdFor", expression: "object.metadata.?annotations[?'\(R.createdFor)'].orValue('')"},
			// deleter is whoever may delete a root, who may also take its
			// metadata away to recover one that is stuck.
			{name: "deleter", expression: "variables.broker || variables.groups.exists(g, g in \(json.Marshal(D.deleters)))"},
			// createMetadata is a create with no finalizer, no owner
			// reference and no label or annotation but the few a root may be
			// created with (ProjectRoot.createMetadata).
			{name: "createMetadata", expression: strings.Join([
				"size(object.metadata.?finalizers.orValue([])) == 0",
				"size(object.metadata.?ownerReferences.orValue([])) == 0",
				for F in ["labels", "annotations"] {
					"object.metadata.?\(F).orValue({}).all(k, k in \(json.Marshal(R.createMetadata[F])))"
				},
			], " && ")
			},
			// removesMetadata is an update that changes no spec and only
			// takes finalizers, owner references, labels and annotations
			// away: what recovers a stuck root.
			{name: "removesMetadata", expression: strings.Join([
				"object.spec == oldObject.spec",
				for F in ["finalizers", "ownerReferences"] {
					"object.metadata.?\(F).orValue([]).all(x, x in oldObject.metadata.?\(F).orValue([]))"
				},
				for F in ["labels", "annotations"] {
					"object.metadata.?\(F).orValue({}).all(k, k in oldObject.metadata.?\(F).orValue({}) && oldObject.metadata.\(F)[k] == object.metadata.\(F)[k])"
				},
			], " && ")
			},
			// write is a create or an update of the root itself, not of its
			// status.
			{name: "write", expression: "request.operation != 'DELETE' && !variables.status"},
			// keepsMetadata is an update that leaves the root's labels,
			// annotations, finalizers and owner references as they were:
			// the broker's change of its spec alone.
			{name: "keepsMetadata", expression: strings.Join([for F, Z in {labels: "{}", annotations: "{}", finalizers: "[]", ownerReferences: "[]"} {
				"object.metadata.?\(F).orValue(\(Z)) == oldObject.metadata.?\(F).orValue(\(Z))"
			}], " && ")
			},
		], (#InstanceMetadataOnly & {keys: K.admission.instanceKeys, exact: [K.admission.managedBy]}).variables, #FinalizersOnly.variables])
		validations: [
			{
				expression:        "request.operation != 'CREATE' || variables.status || ('\(D.claimers)' in variables.groups && size(\(Owners)) > 0 && '\(PA.usernamePrefix)' + \(Owners)[0] == variables.user) || (variables.fallback && variables.broker && size(\(Owners)) > 0 && variables.createdFor == \(Owners)[0])"
				message:           "Only a person in the group \(D.claimers) may create a \(R.kind), as its first owner."
				messageExpression: "'\(D.claimers)' in variables.groups ? variables.user + ' may create ' + variables.what + ' only as its first owner: the first of spec.owners is ' + (size(\(Owners)) > 0 ? \(Owners)[0] : 'missing') + ', and ' + variables.user + ' is not \(PA.usernamePrefix)' + (size(\(Owners)) > 0 ? \(Owners)[0] : '<email>') + '.' : 'Only a person in the group \(D.claimers), through the first-write Backend, may create ' + variables.what + ', and ' + variables.user + ' is not in it.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!variables.write || variables.createdFor == '' || (size(\(Owners)) > 0 && variables.createdFor == \(Owners)[0] && (request.operation == 'CREATE' || variables.createdFor == oldObject.metadata.?annotations[?'\(R.createdFor)'].orValue('')))"
				message:           "A \(R.kind)'s \(R.createdFor) names its first owner, and never changes."
				messageExpression: "variables.what + ' says it was created for ' + variables.createdFor + ', which is not its first owner or not what it said: the annotation \(R.createdFor) names the first owner and never changes.'"
				reason:            "Invalid"
			},
			{
				expression:        "request.operation != 'CREATE' || variables.status || \(Rev) == 0"
				message:           "A \(R.kind) is created with ownersRevision 0."
				messageExpression: "variables.what + ' is created with ownersRevision ' + string(\(Rev)) + ', and a root starts at 0: only the platform broker raises it, with each change of owners.'"
				reason:            "Invalid"
			},
			{
				expression:        "request.operation != 'CREATE' || variables.status || \(json.Marshal(Release)).all(f, !(f in object.spec))"
				message:           "A \(R.kind) is created unreleased, with none of \(strings.Join(Release, ", "))."
				messageExpression: "variables.what + ' is created with ' + \(json.Marshal(Release)).filter(f, f in object.spec).join(', ') + ', and a root is created unreleased: only the platform broker releases it.'"
				reason:            "Forbidden"
			},
			{
				expression:        "request.operation != 'CREATE' || variables.status || \(json.Marshal(Others)).all(f, !(f in object.spec))"
				message:           "A \(R.kind) is created with none of \(strings.Join(Others, ", "))."
				messageExpression: "variables.what + ' is created with ' + \(json.Marshal(Others)).filter(f, f in object.spec).join(', ') + ', and a root is created with owners alone: only the platform broker adds the others.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!variables.write || (('\(RA)' in object.spec) == ('\(DA)' in object.spec) && (!('\(RB)' in object.spec) || '\(RA)' in object.spec) && (!('\(RA)' in object.spec) || timestamp(object.spec.\(DA)) > timestamp(object.spec.\(RA))))"
				message:           "A \(R.kind)'s \(RA) and \(DA) are set together, \(DA) after \(RA), and \(RB) only with them."
				messageExpression: "variables.what + ' is released with ' + \(json.Marshal(Release)).filter(f, f in object.spec).join(', ') + ': \(RA) and \(DA) are set together, \(DA) after \(RA), and \(RB) only with them.'"
				reason:            "Invalid"
			},
			{
				expression:        "request.operation != 'CREATE' || variables.status || variables.createMetadata"
				message:           "A \(R.kind) is created with no finalizer, no owner reference and no label or annotation but \(strings.Join(R.createMetadata.annotations, ", "))."
				messageExpression: "variables.what + ' is created with finalizers, owner references, labels or annotations a root may not be created with: it may carry no finalizer, no owner reference and no label or annotation but \(strings.Join(R.createMetadata.annotations, ", ")).'"
				reason:            "Forbidden"
			},
			{
				expression:        "request.operation != 'UPDATE' || !variables.status || variables.user == '\(U.kro)'"
				message:           "Only KRO may write the status of a \(R.kind)."
				messageExpression: "'Only KRO may write the status of ' + variables.what + ', and ' + variables.user + ' is not KRO.'"
				reason:            "Forbidden"
			},
			{
				expression:        "request.operation != 'UPDATE' || variables.status || (variables.broker && variables.keepsMetadata) || (variables.deleter && variables.removesMetadata) || (variables.user == '\(U.kro)' && variables.metadataOnly) || (variables.user == '\(U.garbageCollector)' && variables.finalizersOnly)"
				message:           "Only the platform broker may change the owners of a \(R.kind)."
				messageExpression: "variables.broker ? 'The platform broker may change only the owners, editors, viewers, ownersRevision, name, description, enabled capabilities, approved hosts, limits\([if Stops.kept {", stops"}, ""][0])\([if ModelShares.kept {", model shares"}, ""][0])\([if Production.enabled {", production source"}, ""][0]) and release fields of ' + variables.what + ', not its metadata.' : variables.user == '\(U.kro)' ? 'KRO may change only the finalizers, the status and its own labels and annotations of ' + variables.what + ', not its spec or other metadata.' : 'Only the platform broker may change the owners of ' + variables.what + ', and ' + variables.user + ' is not it.'"
				reason:            "Forbidden"
			},
			{
				expression:        "request.operation != 'UPDATE' || variables.status || (\(Rev) >= \(OldRev) && (\(All) == \(OldAll) || \(Rev) > \(OldRev)))"
				message:           "A \(R.kind)'s ownersRevision never goes down, and goes up with every change of its owners, editors or viewers."
				messageExpression: "'The ownersRevision of ' + variables.what + ' is ' + string(\(OldRev)) + ', and ' + (\(Rev) < \(OldRev) ? 'may not go down to ' + string(\(Rev)) : 'must go up with the change of members') + ': a change of owners, editors or viewers carries a higher revision than the last.'"
				reason:            "Invalid"
			},
			{
				expression:        "!variables.write || variables.members.all(e, e.matches('\(R.emailPattern)'))"
				message:           "Each owner, editor and viewer of a \(R.kind) is an email address in lower case."
				messageExpression: "'The member ' + variables.members.filter(e, !e.matches('\(R.emailPattern)'))[0] + ' of ' + variables.what + ' is not an email address in lower case.'"
				reason:            "Invalid"
			},
			// A comma in one would make two of it in the annotation.
			{
				let Enabled = "object.spec.?\(R.enabledCapabilities.field).orValue([])"
				expression:        "!variables.write || \(Enabled).all(c, c.matches('\(R.enabledCapabilities.pattern)'))"
				message:           "Each enabled capability of a \(R.kind) is the ID of one."
				messageExpression: "'The enabled capability ' + \(Enabled).filter(c, !c.matches('\(R.enabledCapabilities.pattern)'))[0] + ' of ' + variables.what + ' is not the ID of a capability.'"
				reason:            "Invalid"
			},
			{
				let Approved = "object.spec.?\(R.approvedHosts.field).orValue([])"
				expression:        "!variables.write || \(Approved).all(h, h.matches('\(R.approvedHosts.pattern)'))"
				message:           "Each approved host of a \(R.kind) is a kind, a name and a host."
				messageExpression: "'The approved host ' + \(Approved).filter(h, !h.matches('\(R.approvedHosts.pattern)'))[0] + ' of ' + variables.what + ' is not a kind, a name and a host, with / between them.'"
				reason:            "Invalid"
			},
			if R.approvedPaths.enabled {
				let Opened = "object.spec.?\(R.approvedPaths.field).orValue([])"
				expression:        "!variables.write || \(Opened).all(h, h.matches('\(R.approvedPaths.pattern)'))"
				message:           "Each approved path of a \(R.kind) is an app, a path and a way."
				messageExpression: "'The approved path ' + \(Opened).filter(h, !h.matches('\(R.approvedPaths.pattern)'))[0] + ' of ' + variables.what + ' is not a kind, a name and a path, with a way after them.'"
				reason:            "Invalid"
			},
			if R.approvedAccess.enabled {
				let Opened = "object.spec.?\(R.approvedAccess.field).orValue([])"
				expression:        "!variables.write || \(Opened).all(h, h.matches('\(R.approvedAccess.pattern)'))"
				message:           "Each caller that a \(R.kind) lets in is an app or a block of addresses."
				messageExpression: "'The caller ' + \(Opened).filter(h, !h.matches('\(R.approvedAccess.pattern)'))[0] + ' of ' + variables.what + ' is not an app with a time and methods, and not a block of addresses.'"
				reason:            "Invalid"
			},
			{
				let Limits = "object.spec.?\(R.limits.field).orValue({})"
				let Bad = "!k.matches('\(R.limits.pattern)') || object.spec.\(R.limits.field)[k] < 1"
				expression:        "!variables.write || !\(Limits).exists(k, \(Bad))"
				message:           "Each limit of a \(R.kind) is a number of 1 or more, by a name of the ResourceQuota."
				messageExpression: "'The limit ' + \(Limits).filter(k, \(Bad))[0] + ' of ' + variables.what + ' is not a number of 1 or more, by a name of the ResourceQuota.'"
				reason:            "Invalid"
			},
			// One that is not a JSON object would make the whole annotation
			// unreadable.
			if Stops.kept {
				let Stopped = "object.spec.?\(Stops.field).orValue([])"
				expression:        "!variables.write || \(Stopped).all(s, s.matches('\(Stops.pattern)'))"
				message:           "Each stop of a \(R.kind) is a JSON object on one line, as the platform broker writes it."
				messageExpression: "'A stop of ' + variables.what + ' is not a JSON object on one line that begins with its kind, its name and its authority.'"
				reason:            "Invalid"
			},
			if ModelShares.kept {
				let Shares = "object.spec.?\(ModelShares.field).orValue([])"
				expression:        "!variables.write || \(Shares).all(s, s.matches('\(ModelShares.pattern)'))"
				message:           "Each model share of a \(R.kind) is a kind, a name and dollars."
				messageExpression: "'The model share ' + \(Shares).filter(s, !s.matches('\(ModelShares.pattern)'))[0] + ' of ' + variables.what + ' is not a kind, a name and dollars with two decimals, with / between them.'"
				reason:            "Invalid"
			},
			// An older change would bring a stop back, or lift one.
			if Stops.kept {
				let New = "object.spec.?\(Stops.revisionField).orValue(0)"
				let Old = "oldObject.spec.?\(Stops.revisionField).orValue(0)"
				expression:        "request.operation != 'UPDATE' || variables.status || \(New) >= \(Old)"
				message:           "The \(Stops.revisionField) of a \(R.kind) never goes down."
				messageExpression: "'The \(Stops.revisionField) of ' + variables.what + ' is ' + string(\(Old)) + ', and may not go down to ' + string(\(New)) + '.'"
				reason:            "Invalid"
			},
			if Production.enabled {
				let F = Production.field
				expression:        "request.operation != 'UPDATE' || variables.status || !('\(F)' in oldObject.spec) || object.spec.?\(F) == oldObject.spec.?\(F)"
				message:           "The production source of a \(R.kind) is set once. Only the platform's Git repository ends it."
				messageExpression: "variables.what + ' is production from ' + oldObject.spec.\(F) + ', which is set once: only the platform\\'s Git repository ends or changes it (productionProjects).'"
				reason:            "Forbidden"
			},
			// Each list, then between the lists: one search of every member
			// among all of them, at the most a root holds, is more than the
			// API server lets one expression cost.
			{
				let Twice = "size(l.filter(x, x == e)) > 1"
				expression:        "!variables.write || \(All).all(l, !l.exists(e, \(Twice)))"
				message:           "Each owner, editor and viewer of a \(R.kind) is listed once."
				messageExpression: "'The member ' + \(All).filter(l, l.exists(e, \(Twice))).map(l, l.filter(e, \(Twice))[0])[0] + ' of ' + variables.what + ' is listed more than once: a person has one role on a project.'"
				reason:            "Invalid"
			},
			{
				let Two = {
					for I, A in R.roles for J, B in R.roles if I < J {
						"\(A) and \(B)": "object.spec.?\(R.lists[A]).orValue([]).filter(e, e in object.spec.?\(R.lists[B]).orValue([]))"
					}
				}
				let Both = "(" + strings.Join([for C in Two {C}], " + ") + ")"
				expression:        "!variables.write || size(\(Both)) == 0"
				message:           "Each owner, editor and viewer of a \(R.kind) has one role."
				messageExpression: "'The member ' + \(Both)[0] + ' of ' + variables.what + ' is listed more than once: a person has one role on a project.'"
				reason:            "Invalid"
			},
			{
				expression:        "request.operation != 'DELETE' || variables.deleter"
				message:           "Only the platform broker and the platform's owners may delete a \(R.kind). Deleting it deletes its namespace and everything in it."
				messageExpression: "'Only the platform broker and the platform\\'s owners may delete ' + variables.what + ', and ' + variables.user + ' is neither. Deleting it deletes the namespace ' + request.name + ' and everything in it.'"
				reason:            "Forbidden"
			},
		]
	}

	// project-root-names holds what a root's name may be, when it is
	// created, as it cannot change: a ProjectClaim's name, none of the
	// prefixes the platform keeps, and none of the static reserved names
	// (ProjectRoot.reserved).
	ValidatingAdmissionPolicy: (R.policies.names): spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: [R.group]
			apiVersions: ["*"]
			operations: ["CREATE"]
			resources: [R.plural]
		}]
		variables: [
			{name: "name", expression: "object.metadata.name"},
			{name: "prefixes", expression: json.Marshal(R.prefixes)},
			{name: "reserved", expression: json.Marshal(R.reserved)},
		]
		validations: [
			{
				expression:        "variables.name.matches('\(R.namePattern)')"
				message:           "A project's name is lower-case letters and digits, with single dashes between them."
				messageExpression: "'The name ' + variables.name + ' is not a project name: use lower-case letters and digits, with single dashes between them.'"
				reason:            "Invalid"
			},
			{
				expression:        "size(variables.name) >= \(R.minName) && size(variables.name) <= \(R.maxName)"
				message:           "A project's name is \(R.minName) to \(R.maxName) characters long."
				messageExpression: "'The name ' + variables.name + ' is ' + string(size(variables.name)) + ' characters long, and a project\\'s name is \(R.minName) to \(R.maxName).'"
				reason:            "Invalid"
			},
			{
				expression:        "!variables.prefixes.exists(p, variables.name.startsWith(p))"
				message:           "A project's name may not begin with \(strings.Join(R.prefixes, ", ")), which the platform keeps for its own names."
				messageExpression: "'The name ' + variables.name + ' begins with ' + variables.prefixes.filter(p, variables.name.startsWith(p))[0] + ', and the platform keeps the prefixes \(strings.Join(R.prefixes, ", ")) for its own names.'"
				reason:            "Invalid"
			},
			{
				expression:        "!(variables.name in variables.reserved)"
				message:           "The name is taken by the platform."
				messageExpression: "'The name ' + variables.name + ' is taken by the platform: a component, a namespace, a person or a project claim of the platform has it. Choose another name for the project.'"
				reason:            "Invalid"
			},
		]
	}

	// project-root-configmap-guard lets only KRO write the ConfigMap project
	// in a namespace that carries a root (ProjectRoot.namespaceLabel), the
	// list of owners admission reads: the owners hold admin there, which
	// writes ConfigMaps. The namespace controller deletes it with the
	// namespace. The binding selects the namespaces by the label.
	ValidatingAdmissionPolicy: (R.policies.configMap): spec: {
		failurePolicy: "Fail"
		matchConstraints: {
			resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["configmaps"]
			}]
			namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
		}
		// A delete of every ConfigMap in the namespace, which the
		// namespace controller sends when the namespace is deleted, carries
		// no name: it matches too, as it would delete the ConfigMap project,
		// and only the namespace controller and KRO may send one.
		matchConditions: [{
			name:       "project"
			expression: "request.?name.orValue('') in ['', '\(R.configMap)']"
		}]
		validations: [{
			expression:        "request.userInfo.username == '\(U.kro)' || (request.operation == 'DELETE' && request.userInfo.username == '\(U.namespaceController)')"
			message:           "Only KRO may write the ConfigMap \(R.configMap) of a project's namespace: it lists the project's owners."
			messageExpression: "'Only KRO may ' + request.operation.lowerAscii() + ' the ConfigMap ' + request.namespace + '/\(R.configMap), which lists the project\\'s owners from its \(R.kind), and ' + request.userInfo.username + ' is not KRO.'"
			reason:            "Forbidden"
		}]
	}

	// project-root-released refuses every write in the namespace of a
	// released root, by whoever could have given themselves access there. The
	// broker deletes the platform's own RoleBindings at the release
	// (ProjectRoot.cut), and, once this policy holds, the ones people made by
	// hand, so that nobody makes one again after it looked. A token of a
	// ServiceAccount a person kept is what is left for it to refuse.
	// The binding selects the namespaces by ProjectRoot.releasedLabel.
	//
	//   - A person, by the authenticator's prefix, oidc:, is refused every
	//     create, update, delete and connect, which is kubectl exec, attach,
	//     port-forward and proxy. The site's owners are let through, as the
	//     platform's operators.
	//   - A ServiceAccount is refused too, since a person who held admin may
	//     hold a token of one, but for the platform's own, by their namespace,
	//     and the workloads of the namespace itself, which keep running: a
	//     token bound to a pod carries the pod's name.
	//   - The cluster's own components, the nodes and the control plane, are
	//     neither.
	//
	// Admission never sees a read.
	ValidatingAdmissionPolicy: (R.policies.released): spec: {
		// The namespaces of ServiceAccounts that are let through: the names
		// no project may take (Projects.reserved), the platform's namespaces
		// among them, and kube-*. ProjectRoot.reserved also has every
		// ProjectClaim, whose ServiceAccounts are a project's.
		let Platform = list.SortStrings([for N, _ in Projects.reserved {N}])
		failurePolicy: "Fail"
		matchConstraints: {
			resourceRules: [{
				apiGroups: ["*"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE", "CONNECT"]
				resources: ["*/*"]
				// A namespace selector does not exclude a cluster-scoped
				// object, so the scope does.
				scope: "Namespaced"
			}]
			namespaceSelector: matchLabels: (R.releasedLabel): "true"
		}
		variables: [
			{name: "user", expression: "request.userInfo.username"},
			{name: "person", expression: "variables.user.startsWith('\(PA.usernamePrefix)') && !('\(D.deleters[0])' in request.userInfo.?groups.orValue([]))"},
			// account is the namespace of the ServiceAccount that asks, or
			// empty.
			{name: "account", expression: "variables.user.startsWith('system:serviceaccount:') ? variables.user.split(':')[2] : ''"},
			{name: "platform", expression: "variables.account.startsWith('kube-') || variables.account in \(json.Marshal(Platform))"},
			{name: "workload", expression: "variables.account == request.namespace && 'authentication.kubernetes.io/pod-name' in request.userInfo.?extra.orValue({})"},
		]
		validations: [{
			expression:        "!variables.person && (variables.account == '' || variables.platform || variables.workload)"
			message:           "The project is released: nobody may change its namespace until it is claimed again."
			messageExpression: "'released: project ' + request.namespace + ' is released, so ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' there. Claim the project again before its hold ends to change it.'"
			reason:            "Forbidden"
		}]
	}

	// project-root-pairing pairs a person with their project
	// (Delegated_Writes interview Q2): in a namespace that carries a root, a
	// person writes a contract kind only as an owner the root lists. RBAC
	// cannot say so: the writes impersonator may name the owners of every
	// root and the owner group of every root, so it could name an owner of
	// one project with another's group. Admission sees the impersonated
	// person, never the impersonator, so the rule holds for a delegated
	// write and for the person's own kubectl alike: an owner is an owner by
	// either path. It reads the owners from the namespace's ConfigMap
	// project, which only KRO writes (project-root-configmap-guard), and
	// refuses when that ConfigMap is missing. It decides by the person's
	// name alone, not by their groups, so an owner of two projects, whose
	// token carries both owner groups, is refused in neither.
	//
	// A person is a name with the authenticator's prefix, oidc:. Service
	// accounts and the cluster's own controllers, which update an
	// instance's finalizers and status and delete it with its namespace,
	// are not people. The site's owners, cluster admins whom no delegated
	// write can name (the writes Backend never forwards their group), are
	// let through.
	if len(Contracts) > 0 {
		let Contract = [for C in Contracts {C}]
		ValidatingAdmissionPolicy: (R.policies.pairing): spec: {
			failurePolicy: "Fail"
			paramKind: {apiVersion: "v1", kind: "ConfigMap"}
			matchConstraints: {
				resourceRules: [for C in Contract {
					apiGroups: [C.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: [C.resource]
				}]
				namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
			}
			matchConditions: [{
				name:       "person"
				expression: "request.userInfo.username.startsWith('\(PA.usernamePrefix)') && !('\(D.deleters[0])' in request.userInfo.?groups.orValue([]))"
			}]
			variables: [{
				name:       "owners"
				expression: "params.?data[?'owners'].orValue('').split('\\n').filter(e, e != '').map(e, '\(PA.usernamePrefix)' + e)"
			}]
			validations: [{
				expression:        "request.userInfo.username in variables.owners"
				message:           "Only an owner of the project may write its contract kinds."
				messageExpression: "'pairing: ' + request.userInfo.username + ' is not an owner of project ' + request.namespace + ', so may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + request.name + ' there. The project\\'s owners are listed on its root.'"
				reason:            "Forbidden"
			}]
		}

		// project-root-binding holds a delegated write to the one object
		// its record names (Delegated_Writes interview Q13): a request that
		// carries the extras the writes Backend maps from a record's
		// project, kind, name and request id is for that namespace, kind
		// and name alone, or it is refused. A contract record names the
		// kind, such as TemporalNamespace, and a form's its resource, such as
		// temporalnamespaces, so either is taken. A request without them, a
		// person's own kubectl, is not its concern. The record's API group
		// is not among the extras, and the content of the write is not
		// bound. A first write, of a ProjectRoot, carries them too: it is
		// for the root of the project's name alone.
		ValidatingAdmissionPolicy: (R.policies.binding): spec: {
			let X = D.claims
			failurePolicy: "Fail"
			matchConstraints: resourceRules: list.Concat([[for C in Contract {
				apiGroups: [C.group]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: [C.resource]
			}], [{
				apiGroups: [R.group]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: [R.plural]
			}]])
			matchConditions: [{
				name:       "delegated"
				expression: "\(json.Marshal(D.extras)).exists(k, k in request.userInfo.?extra.orValue({}))"
			}]
			variables: [
				{name: "extra", expression: "request.userInfo.extra"},
				for XK, _ in X {
					name:       strings.Replace(strings.Replace(strings.TrimPrefix(XK, "delegated.holos.run/"), "-", "", -1), "/", "", -1)
					expression: "size(variables.extra[?'\(XK)'].orValue([])) == 1 ? variables.extra['\(XK)'][0] : ''"
				},
				// root is a first write, of the project's root, a
				// cluster-scoped object of the project's name.
				{name: "root", expression: "request.resource.group == '\(R.group)' && request.resource.resource == '\(R.plural)'"},
			]
			validations: [{
				expression:        "variables.project != '' && variables.kind != '' && variables.name != '' && variables.requestid != '' && variables.kind in [request.kind.kind, request.resource.resource] && variables.name == request.name && (variables.root ? variables.project == request.name : variables.project == request.namespace)"
				message:           "A delegated write is for the one object its record names."
				messageExpression: "'binding: the record of request ' + variables.requestid + ' is for ' + variables.kind + ' ' + (variables.root ? '' : variables.project + '/') + variables.name + ', not ' + request.kind.kind + ' ' + (request.?namespace.orValue('') != '' ? request.namespace + '/' : '') + request.name + '.'"
				reason:            "Forbidden"
			}]
		}
	}

	// The owners' Applications (ProjectRoot.git). A project's owners hold
	// admin in its namespace, a root's and a ProjectClaim's alike, and this
	// aggregates into admin alone, so no editor or viewer writes one.
	if R.git.enabled {
		ClusterRole: (R.git.adminRole): {
			metadata: labels: "rbac.authorization.k8s.io/aggregate-to-admin": "true"
			rules: [{
				apiGroups: ["argoproj.io"]
				resources: ["applications"]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}]
		}
	}

	// project-root-applications holds every Application outside Argo CD's
	// own namespace, whoever writes it, to the namespace of a project, claimed
	// in the console or in git, and to that project's AppProject, which Argo CD
	// holds it to again. It syncs
	// plain manifests: directory.recurse is what makes Argo CD read a
	// directory as it is, where it would otherwise run Kustomize or Helm on
	// one that holds their files. It makes and labels no Namespace, which
	// Argo CD would do past the AppProject, and it has no finalizer, which
	// would hold the namespace of a deleted root once its AppProject is
	// gone. The finalizers are the API server's own, of a delete by kubectl.
	ValidatingAdmissionPolicy: (R.policies.applications): spec: {
		let S = "object.spec"
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["argoproj.io"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE"]
			resources: ["applications"]
		}]
		matchConditions: [{
			name:       "outside-argo-cd"
			expression: "request.namespace != '\(ArgoCD.namespace)'"
		}]
		variables: [
			{name: "what", expression: "'Application ' + request.namespace + '/' + request.name"},
			{name: "project", expression: "'\(strings.Replace(R.names.appProject, "%s", "' + request.namespace", 1))"},
			{name: "sources", expression: "(has(\(S).source) ? [\(S).source] : []) + \(S).?sources.orValue([])"},
		]
		validations: [
			{
				expression:        "namespaceObject.metadata.?labels[?'\(R.projectLabel)'].orValue('') == request.namespace"
				messageExpression: "variables.what + ' is not in the namespace of a project: only there may an Application be outside \(ArgoCD.namespace).'"
				reason:            "Forbidden"
			},
			{
				expression:        "\(S).project == variables.project"
				messageExpression: "variables.what + ' must be in the AppProject ' + variables.project + ', not ' + \(S).project + '.'"
				reason:            "Forbidden"
			},
			{
				expression:        "\(S).destination.?server.orValue('') == 'https://kubernetes.default.svc' && \(S).destination.?name.orValue('') == '' && \(S).destination.?namespace.orValue('') == request.namespace"
				messageExpression: "variables.what + ' must have the destination server https://kubernetes.default.svc and namespace ' + request.namespace + '.'"
				reason:            "Forbidden"
			},
			{
				expression:        "size(variables.sources) > 0 && variables.sources.all(s, s.repoURL.startsWith('https://') && !has(s.chart) && !has(s.helm) && !has(s.kustomize) && !has(s.plugin) && s.?directory.?recurse.orValue(false) && !has(s.directory.jsonnet)) && !has(\(S).sourceHydrator)"
				messageExpression: "variables.what + ': every source must be a git repository at an https:// URL, of plain manifests, with directory.recurse true and no helm, kustomize, plugin, jsonnet, chart or source hydrator.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!has(object.operation) || size(object.operation.?sync.?manifests.orValue([])) == 0"
				messageExpression: "variables.what + ': a sync operation may not carry manifests.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!has(\(S).syncPolicy) || (!has(\(S).syncPolicy.managedNamespaceMetadata) && !\(S).syncPolicy.?syncOptions.orValue([]).exists(o, o.startsWith('CreateNamespace')))"
				messageExpression: "variables.what + ' may not create or label a Namespace: leave out CreateNamespace and managedNamespaceMetadata.'"
				reason:            "Forbidden"
			},
			{
				expression:        "object.metadata.?finalizers.orValue([]).all(f, f in ['foregroundDeletion', 'orphan'])"
				messageExpression: "variables.what + ' may have no finalizer: it would hold the project\\'s namespace when the project is deleted.'"
				reason:            "Forbidden"
			},
		]
	}

	// project-root-git-writes refuses Argo CD's create or update of a kind
	// marked for git in the namespace of a released root. The release deletes
	// the project's agent and cuts its people's access, and an Application
	// that heals itself would make the agent again before KRO has taken the
	// AppProject away. It reads the release from the root itself: the
	// binding hands the policy every root, and all but the namespace's own
	// pass. kro-argocd-namespace-guard says which kinds Argo CD may write.
	//
	// The API server looks for the roots before it reads the conditions, so whoever
	// writes a matched kind waits for them, and is refused while the cluster has none.
	// So it leaves out the core kinds, which Kubernetes, istiod and KRO write in
	// each project too. project-app-objects holds those by the label of the namespace.
	if len(R.git.kinds) > 0 {
		ValidatingAdmissionPolicy: (R.policies.gitWrites): spec: {
			failurePolicy: "Fail"
			paramKind: {apiVersion: R.apiVersion, kind: R.kind}
			matchConstraints: {
				resourceRules: [for G in GitKinds if G.group != "" {
					apiGroups: [G.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: [G.resource]
				}]
				namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
			}
			matchConditions: [{
				name:       "argocd"
				expression: "request.userInfo.username == '\(U.argoCD)'"
			}]
			validations: [{
				expression:        "params.metadata.name != request.namespace || params.spec.?\(R.release.releasedAt).orValue('') == ''"
				messageExpression: "'Argo CD may not ' + request.operation.lowerAscii() + ' ' + request.kind.kind + ' ' + request.namespace + '/' + request.name + ': the project ' + request.namespace + ' is released.'"
				reason:            "Forbidden"
			}]
		}
		ValidatingAdmissionPolicyBinding: (R.policies.gitWrites): spec: paramRef: {
			selector: {}
			parameterNotFoundAction: "Deny"
		}
	}

	// Each policy has its binding, in the wave before the definition, so the
	// policies hold before KRO serves the kind.
	for P in [R.policies.writers, R.policies.names, R.policies.configMap, R.policies.released, if len(Contracts) > 0 {R.policies.pairing}, if len(Contracts) > 0 {R.policies.binding}, R.policies.applications, if len(R.git.kinds) > 0 {R.policies.gitWrites}] {
		ValidatingAdmissionPolicy: (P): metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		ValidatingAdmissionPolicyBinding: (P): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: P
				validationActions: ["Deny"]
				if P == R.policies.configMap {
					matchResources: namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
				}
				if P == R.policies.released {
					matchResources: namespaceSelector: matchLabels: (R.releasedLabel): "true"
				}
				if P == R.policies.pairing {
					matchResources: {
						namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
						// Creates only: an update and a delete are the next
						// binding's, and so is a create of a kind that the
						// platform writes too.
						resourceRules: [for C in Contracts if !C.platforms {
							apiGroups: [C.group]
							apiVersions: ["*"]
							operations: ["CREATE"]
							resources: [C.resource]
						}]
					}
					// The namespace's own ConfigMap project: no namespace
					// here means the request's. A write refused when it is
					// missing.
					paramRef: {
						name:                    R.configMap
						parameterNotFoundAction: "Deny"
					}
				}
			}
		}
	}

	// The pairing policy's binding for an update and a delete. The API
	// server finds a binding's param before it reads the policy's match
	// conditions, so an update or a delete when the ConfigMap project is
	// missing is decided here, whoever sends it. It is missing only while
	// the root's namespace is deleted, when the namespace controller deletes
	// every object of the namespace and the ConfigMap may go first, and KRO
	// takes its finalizer off each instance, or before KRO wrote it, when
	// the namespace holds no contract object yet. Both then pass: refusing
	// them would keep a deleted root's namespace Terminating for ever. A
	// person's update or delete with the ConfigMap in place is paired as a
	// create is.
	//
	// A create of a kind that the platform writes too (Contracts.platforms) is
	// here for the same reason: KRO writes the policies that close a new project
	// beside its ConfigMap, in any order. A person has no right in the namespace
	// before KRO bound the roles there.
	if len(Contracts) > 0 {
		ValidatingAdmissionPolicyBinding: "\(R.policies.pairing)-delete": {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: R.policies.pairing
				validationActions: ["Deny"]
				matchResources: {
					namespaceSelector: matchExpressions: [{key: R.namespaceLabel, operator: "Exists"}]
					resourceRules: [for C in Contracts {
						apiGroups: [C.group]
						apiVersions: ["*"]
						operations: [if C.platforms {"CREATE"}, "UPDATE", "DELETE"]
						resources: [C.resource]
					}]
				}
				paramRef: {
					name:                    R.configMap
					parameterNotFoundAction: "Allow"
				}
			}
		}
	}
}
