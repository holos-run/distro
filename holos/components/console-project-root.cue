package holos

import "list"

// ProjectRoot is the root kind of a console project (the Delegated_Writes
// planning project, the-project-root-kind-in-its-smallest-form; Platform_Broker
// interview Q19, Platform_Broker_Agent interview Q8 and Q20): one ProjectRoot,
// named for the project, which KRO expands into the project's Namespace of
// the same name and what a ProjectClaim's namespace gets
// (Platform_Broker_Agent, the-project-root-composition-in-full). It is a
// composition of its own, with no Claim child, so on a cluster
// without static sites it does not need Substrate:
//
//   - the Namespace, labelled with namespaceLabel, which admission policies
//     select the namespaces that carry a root by, in the mesh as a
//     ProjectClaim's (Istio.ambient), labelled holos.run/project with
//     the root's name, and annotated with the project's name and description
//     (details) and the capabilities its owners enabled
//     (enabledCapabilities);
//   - the owner, editor and viewer groups, their Keycloak Groups, and the
//     RoleBindings in the namespace of the owner group to the ClusterRole
//     admin and of the editor group to edit, and, on a cluster whose viewers
//     have kubectl (ProjectViewer), of the viewer group to view,
//     which only reads, as a ProjectClaim's;
//   - on a cluster that runs holos-api (HolosAPI.enabled), the RoleBinding
//     of each of the three groups to the Holos API's role of its rank in the
//     namespace (apiBindings), as a ProjectClaim's, so a person uses the API
//     and the cluster's connector on the project as soon as the root is made;
//   - on a cluster whose projects read their telemetry (TelemetryReader), the
//     RoleBinding of each of the three groups to the role that reads it, as a
//     ProjectClaim's;
//   - one GroupMembership for each group, which makes the people the root
//     lists in the role members of it by email, and which never gates the
//     root's readiness: a person with no Keycloak user does not hold the
//     project back, and is listed in the root's status (waiting);
//   - the ReferenceGrant in keycloak that lets the Group and the
//     GroupMembership name the realm's Instance;
//   - the ConfigMap project, with the owners, editors and viewers keys, as a
//     ProjectClaim's has, which only KRO may write (configMapGuard);
//   - kubectl for the owners and the editors, and for the viewers where
//     ProjectViewer is on: the GroupGrant project-<name> of
//     their groups for the kubectl Backend, as a ProjectClaim's, and the
//     kubectl impersonator's identity role for the project
//     (names.kubectlIdentity), which lets that impersonator impersonate them
//     and their groups, by name, and aggregates into kubectl.role, bound to
//     it;
//   - the ResourceQuota and the LimitRange a ProjectClaim's namespace gets,
//     of the cluster's default figures, or of the ones the project's owners
//     raised, up to the cluster's maximum (limits, Cluster.claimQuota);
//   - the AuthorizationPolicy a ProjectClaim's namespace gets, which lets
//     the platform's services in at the project's databases
//     (ProjectCallers.databases), and the one that closes the namespace to
//     every other (ProjectCallers.others);
//   - the GroupGrant <name>.delegated-writes in the authenticator's
//     namespace, which lets the delegated writes' Backend forward the
//     owner group, the one group a record for the project carries;
//   - on a cluster that names holos-broker, the RoleBinding of the
//     broker's seeding role (HolosBroker.seed) to the broker in the
//     namespace (names.seedBinding): the one Secret it writes there,
//     the project agent's provisioning Secret;
//   - the writes impersonator's identity grant for the project, a
//     ClusterRole (identityRole) that aggregates into the writes account's
//     identity role, and the RoleBinding of that account's action role in
//     the namespace (writesBinding): the constrained grants of
//     DelegatedWrites.roles;
//   - on a cluster with static sites (sites), what a site's actor needs
//     (Static_Sites, actors-for-console-projects): the atespace of the
//     root's name, which holos-api edits, and the project's part of the
//     sites' zone, *.<name>.sites.<domain>, a listener, a wildcard
//     certificate and a route to the gate, as a ProjectClaim's. None of it
//     depends on the release: a released project's sites are cut off by
//     holos-api, and the root's deletion takes the rest.
//
// The root's spec carries the release fields (release), which the platform
// broker writes when the project is released (Platform_Broker_Agent,
// release-and-the-hold). While releasedAt is set the definition renders
// none of the RoleBindings that give people access (cut), nor the writes
// impersonator's identity grant; the broker deletes them itself at the
// release, with the project agent, and KRO renders them again once a claim
// before deleteAt clears
// the release. The definition also labels the namespace as released
// (releasedLabel), where project-root-released refuses every write by a person
// until the project is claimed again. The broker then deletes the RoleBindings
// people made by hand, which nobody can make again meanwhile, and a claim
// again does not restore those.
//
// A delegated write is an owner's alone (Delegated_Writes interview Q4): the
// editors are in neither the writes impersonator's identity grant nor the
// delegated writes' GroupGrant.
//
// Left out on purpose:
//
//   - everything else Substrate adds: the atespace on a cluster without
//     static sites; the ate-client ServiceAccount and the namespace label
//     that admits a namespace's pods to Substrate's API, so no pod of the
//     project acts on its atespace; and the atespace's ListenerSet,
//     HTTPRoute and certificate on the shim, with the AuthorizationPolicy
//     there that admits its hosts. A ProjectClaim's rule on the shim leaves
//     a site's actor out (HolosAPI.shim.hosts). A root has no listener, no
//     route and no rule there, so the shim admits none of its actors, and a
//     site is reached through the gate alone;
//   - every object of holos-api, but for each group's API role
//     (apiBindings), which every ProjectClaim has.
//
// The ResourceGraphDefinition, and the policies of who writes a root and
// which names it may take, are the console-project-root component's
// (components/console-project-root); KRO's access to the kind, kro-crd-guard's
// admission of its CRD and kro-child-guard's hold on its children are the
// kro component's (components/kro), where the cluster names
// console-project-root. kro-argocd-namespace-guard refuses Argo CD's write
// in a root's namespace, but for the kinds marked for git
// (components/project/app_admission.cue).
//
// Cluster-scoped, against the practice of namespaced kinds
// (library practices/custom-resources.md), under its exceptions 1 and 2: a
// root makes a Namespace, a cluster-scoped object that a namespaced owner
// cannot own, and its name becomes that Namespace's name, which must be
// unique on the whole cluster. project-root-writers and project-root-names
// hold its writers and its names, as the practice asks of every exception.
ProjectRoot: {
	enabled: Takes["console-project-root"]

	group:      "console.holos.run"
	version:    "v1alpha1"
	kind:       "ProjectRoot"
	plural:     "projectroots"
	definition: "project-root"
	crd:        "\(plural).\(group)"
	apiVersion: "\(group)/\(version)"

	// namespaceLabel is the label of the Namespace a root makes, whose value
	// is the root's name. The admission policies of delegated writes
	// (admission-policies-for-pairing-and-binding) and the ConfigMap guard
	// select the namespaces that carry a root by it, so a namespace a
	// ProjectClaim made in git, which never carries it, is untouched.
	// kro-child-guard refuses it on a Namespace any other instance writes,
	// and KRO's own instance labels on the Namespace say the same thing in
	// labels no definition can set.
	namespaceLabel: "console.holos.run/project-root"

	// projectLabel is the label of the Namespace of every project, claimed in
	// the console or in git, whose value is the project's name.
	projectLabel: "holos.run/project"

	// releasedLabel is the label of the Namespace a root makes that says
	// whether the root is released, "true" or "false". The policy
	// policies.released holds in the namespaces where it is "true".
	releasedLabel: "console.holos.run/released"

	// configMap is the ConfigMap in the root's namespace that describes the
	// project, as a ProjectClaim's does (#ClaimRender, components/project):
	// name, owners, editors and viewers, one email a line, ownerGroup and
	// ownersRevision. The
	// pairing policy reads its owners.
	configMap: "project"

	// roles are the roles of a console project, a ProjectClaim's
	// (#ProjectRoles), and lists the field of the root's spec that lists the
	// people of each, by email. role is the one every root has someone in, and
	// the one a delegated write is made in. editorRole is the ClusterRole the
	// editor group is bound to in the namespace, as a ProjectClaim's
	// (#ProjectRoleAccess); the viewer group is bound to ProjectViewer.role,
	// where the cluster has it.
	roles: ["owner", "editor", "viewer"]
	role: "owner"
	lists: {for R in roles {(R): "\(R)s"}}
	editorRole: "edit"

	// waiting is the field of a root's status that lists the people of the
	// three lists with no Keycloak user yet, by email, which the platform
	// broker reports to the console.
	waiting: "pendingMembers"

	// The names of a root's children, for a root of name %s: the owner
	// group's Group and GroupMembership, as a ProjectClaim names them
	// (components/project/claim.cue); the owners' RoleBinding; the
	// ReferenceGrant in keycloak, whose dot no ProjectClaim's or App's
	// project-%s can hold, since neither name has one, so a root and a
	// claim never name the same grant; and the writes impersonator's
	// identity ClusterRole.
	names: {
		groups: {for R in roles {(R): "%s-roles-\(R)"}}
		group:          groups[role]
		roleBinding:    "%s-\(role)s"
		editorBinding:  "%s-editors"
		viewerBinding:  ProjectViewer.binding
		referenceGrant: "%s.project-root"
		identityRole:   "project-root-%s-writes-identity"
		writesBinding:  "%s-delegated-writes"
		// The RoleBinding of the platform broker's seeding role
		// (HolosBroker.seed) to the broker, on a cluster that names
		// holos-broker.
		seedBinding: "%s-holos-broker-seed"
		groupGrant:  "%s.\(PlatformAuthenticator.delegatedWrites.writes.backend)"
		// The kubectl Backend's GroupGrant, named as a ProjectClaim's, the
		// one name kro-groupgrants admits for that Backend; and the kubectl
		// impersonator's identity role. A root and a claim of one name
		// never both exist: the root's name is no claim's
		// (project-root-names), and KRO adopts no object of the name that
		// another made (kro-child-guard).
		kubectlGroupGrant: "project-%s"
		kubectlIdentity:   "project-root-%s-kubectl-identity"
		// The namespace's quota and its container defaults, named as a
		// ProjectClaim's: Kubernetes' message for a pod over the quota
		// names the quota, which says whom to ask.
		quota:      "platform-quota-ask-site-owners"
		limitRange: "platform-default"
		// The policy that lets the platform's services in at the project's
		// databases, named as a ProjectClaim's.
		databaseCallers: ProjectCallers.databases.name
		// The policy that closes the namespace to every other, named as a
		// ProjectClaim's.
		otherProjects: ProjectCallers.others.name
		// The project's AppProject, in Argo CD's namespace, where a
		// ProjectClaim's has the claim's own name: no claim and no root may
		// be named with the prefix project-, so it is never another's.
		appProject: "project-%s"
	}

	// git is how a project's owners keep its resources in git repositories of
	// theirs (Platform_Broker_Agent,
	// opening-the-argo-cd-guard-for-contract-kinds; From_Test_To_Production,
	// argo-cd-syncs-a-projects-private-repository; docs/project-git.md): an
	// Argo CD Application they write in the project's namespace, in the
	// project's AppProject (names.appProject), which allows the project's own
	// repositories, that namespace and the kinds marked for git (GitKinds)
	// alone.
	//
	//   - enabled is whether the cluster names a repository
	//     (Cluster.projectRepositories). A cluster that names none still
	//     gives each root its AppProject, which allows no source, so the
	//     definition's children do not change with the setting; Argo CD
	//     reads no Application outside its own namespace, and no owner may
	//     write one.
	//   - repositories are what a project may connect. They reach no
	//     AppProject: capabilities-repositories writes the exact address of
	//     each repository that a project connected into that project's own
	//     (Capabilities.repositories), and the definition leaves the list out.
	//     An address that two projects may use is one that both connected,
	//     since Argo CD gives a private repository's files from its cache to
	//     every AppProject that allows the address.
	//   - The AppProject of a root is the definition's. For a ProjectClaim
	//     capabilities-repositories makes one of the same name and shape beside
	//     the claim's own, once the claim connected a repository.
	//   - adminRole is the ClusterRole that aggregates into admin and lets a
	//     project's owners write Applications in their namespace;
	//     project-root-applications refuses one in any namespace that is no
	//     project's.
	//   - kinds are the marked kinds, as <group>/<resource>, and whitelist as
	//     an AppProject names them.
	//   - platformNames are the objects that the platform or Kubernetes writes in
	//     each project, by kind, which no repository of a project may write or
	//     prune: those that a claim's own manifests may not name, and the
	//     ServiceAccount that acts for the project on Substrate.
	git: {
		enabled:      ProjectRoot.enabled && len(repositories) > 0
		repositories: Cluster.projectRepositories
		adminRole:    "project-applications-admin"
		kinds: [for KEY, _ in GitKinds {KEY}]
		whitelist: [for K in GitKinds {group: K.group, kind: K.kind}]
		platformNames: {
			for KIND, NAMES in #ReservedManifestNames {
				(KIND): list.SortStrings(list.Concat([[for N, _ in NAMES {N}], if KIND == "ServiceAccount" {[Substrate.client.serviceAccount]}]))
			}
		}
	}

	// apiBindings are the RoleBindings of the project's groups to the Holos
	// API's ClusterRoles in the root's namespace, by project role, named and
	// ranked as a ProjectClaim's (components/project/claim.cue): the
	// definition renders each where the cluster runs holos-api
	// (HolosAPI.enabled), and kro-child-guard holds each to its group and
	// its ClusterRole.
	apiBindings: [ROLE=string]: {
		name:        "%s-\(ROLE)s-holos-api"
		clusterRole: HolosAPI.roles[(HolosAPI.#RoleOf & {ownerAccess: "admin"})[ROLE]]
	}
	for ROLE in roles {apiBindings: (ROLE): _}

	// cut are the names of the RoleBindings that give people access to the
	// root's namespace. None renders while the root is released, and the
	// platform broker, which knows them by these names, deletes each itself
	// at the release (HolosBroker.release). The telemetry's it does not know by
	// name yet: it finds them after, with each other binding that gives people
	// access.
	cut: [names.roleBinding, names.editorBinding, if ProjectViewer.enabled {names.viewerBinding}, for ROLE in roles {apiBindings[ROLE].name}, if TelemetryReader.enabled for ROLE in roles {TelemetryReader.bindings[ROLE].name}]

	// kubectl is how the root's owners and editors, and its viewers
	// where ProjectViewer is on, reach their namespace
	// with kubectl, as a ProjectClaim's do: the kubectl Backend forwards
	// their groups by the root's GroupGrant, and its impersonator, which
	// impersonates each person with the classic verb, may impersonate them
	// and the groups by each root's identity role
	// (names.kubectlIdentity), which aggregates by label into role, bound
	// to that impersonator. A root's role binds nothing itself, so KRO
	// writes no ClusterRoleBinding and needs no bind on it, and a person
	// the root drops leaves the role with the next apply.
	kubectl: {
		role:  "project-root-kubectl-identity"
		label: "console.holos.run/aggregate-to-kubectl-identity"
	}

	// quota is the root's namespace's ResourceQuota and LimitRange figures:
	// the cluster's default for a ProjectClaim that asks for none, or what
	// the project's owners raised it to (limits), up to the cluster's maximum
	// (Cluster.claimQuota). The site's owners set the default and the maximum
	// for every claim and root on the cluster.
	quota: {
		figures: Cluster.claimQuota.default
		// room is the room for one restore of a database, on top of each
		// figure.
		room: Rooms.room
		// waypointRoom is the room for the project's waypoint, on top of both.
		waypointRoom: Rooms.waypointRoom
		let Rooms = #QuotaHard & {"figures": figures, restore: Cluster.claimQuota.restore, waypoint: Capabilities.access.waypoint.room}
		hard: (#RaisedHard & {
			"limits": "schema.spec.?\(limits.field)"
			default:  figures
			max:      Cluster.claimQuota.max
			restore:  Cluster.claimQuota.restore
			waypoint: Capabilities.access.waypoint.room
		}).hard
		containerDefaults: Cluster.claimQuota.containerDefaults
	}

	// release are the spec fields the platform broker writes when the
	// project is released (Platform_Broker_Agent, release-and-the-hold),
	// and clears when it is claimed again before deleteAt: when, by whom,
	// and when the root is to be deleted. A root is created with none of
	// them, and only the broker writes them (project-root-writers).
	release: {
		releasedAt: "releasedAt"
		releasedBy: "releasedBy"
		deleteAt:   "deleteAt"
		// timePattern is an RFC 3339 time in UTC, to the second, as the
		// broker writes it.
		timePattern: "^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"
	}

	// details are the project's name and description, which the platform
	// broker writes from the console's owner-change record, with the
	// members and under their ownersRevision, and which the definition
	// writes to the root's namespace as annotations: what the project is
	// for, where the people and the agents on the cluster read it. holos-api
	// reads the same annotations. max is the most characters of each, the
	// limits of holos-run/api's delegation package. A change of them alone
	// may leave ownersRevision as it is: the broker fills them in on a root
	// whose definition had no such fields when the change applied.
	details: {
		displayName: {field: "displayName", annotation: "holos.run/display-name", max: 63}
		description: {field: "description", annotation: "holos.run/description", max: 500}
	}

	// enabledCapabilities are the capabilities that the project's owners
	// enabled on this cluster in the console (Capability_Catalog,
	// a-project-owner-enables-a-capability), which the platform broker writes
	// from the console's owner-change record, as the details, and which the
	// definition writes to the root's namespace as one annotation, joined with
	// commas. Neither makes a capability available: the Capability still says
	// which projects may use it. holos-api and #CapabilityAdmission read the
	// annotation. A project claimed in Git has no root: the broker writes the
	// annotation on its namespace itself, with the revision it came from
	// beside it. HolosBroker.choicesGuard holds who writes the two. max is the
	// most a record lists, and pattern the ID of a capability.
	enabledCapabilities: {
		field:              "enabledCapabilities"
		annotation:         "holos.run/enabled-capabilities"
		revisionAnnotation: "console.holos.run/enabled-capabilities-revision"
		max:                200
		pattern:            "^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$"
	}

	// approvedHosts are the hosts outside the cluster that the project's owners
	// approved, each for one app or agent (the Tools_And_Outside_Services
	// planning project, the-cluster-holds-an-owners-approval), which the
	// platform broker writes as it writes enabledCapabilities, from the same
	// record and under the same revision, and which the definition writes to the
	// root's namespace as one annotation, joined with commas. Each is
	// <kind>/<name>/<host>: the object that names the host, or Pod and the value
	// of the pods' label app.kubernetes.io/name. The broker leaves out what the
	// platform team denies (OutsideHosts.owners), and the policy outside-hosts
	// reads the annotation after its own deny lists. HolosBroker.choicesGuard
	// holds who writes it. max is the most a record lists, and pattern one of
	// them: a comma in one would make two of it.
	approvedHosts: {
		field:      "approvedHosts"
		annotation: "holos.run/approved-hosts"
		max:        100
		pattern:    "^[A-Za-z0-9]{1,63}/[-A-Za-z0-9._]{1,253}/[-a-z0-9.]{1,253}$"
	}

	// approvedPaths are the paths of its apps that the project's owners opened to
	// programs (the Temporal_And_Events planning project,
	// an-owner-opens-an-app-to-programs), on a cluster that runs the capabilities
	// (Capabilities.enabled). The platform broker writes them as it writes
	// approvedHosts, and the annotation goes the same way. Each is
	// <kind>/<name><path> <way>, and then <secret>/<key>, or <issuer> <subject>...,
	// with a space between each two (PathApproval.String of holos-run/api's
	// delegation package). The broker leaves out what the platform team denies
	// (Capabilities.programPaths), and the gate of the workloads reads the annotation
	// after its own lists. HolosBroker.choicesGuard holds who writes it.
	approvedPaths: {
		enabled:    Capabilities.enabled
		field:      "approvedPaths"
		annotation: "holos.run/approved-paths"
		max:        100
		pattern:    "^[A-Za-z0-9]{1,63}/[-A-Za-z0-9.]{1,253}/[-A-Za-z0-9._~/]{1,200} [a-z-]{1,32}( [-A-Za-z0-9._~:/@+=|*]+){0,11}$"
	}

	// approvedAccess are the apps of other projects and the blocks of addresses that the
	// project's owners let in (the Project_Claim_Waypoints planning project,
	// ask-and-approve-in-the-console-and-over-mcp), on a cluster that runs
	// capabilities-access (Capabilities.access.enabled). The platform broker writes
	// them as it writes approvedHosts, and the annotation goes the same way. Each is
	// App/<project>/<ServiceAccount>/<service> <seconds> <methods>, and then the paths,
	// with a space between each two, or Addresses/<block> (AccessApproval.String of
	// holos-run/api's delegation package). The broker judges none of them:
	// capabilities-access compares each with the lists of the platform team
	// (Cluster.projectAccess) and writes the policies. HolosBroker.choicesGuard holds
	// who writes it.
	approvedAccess: {
		enabled:    Capabilities.access.enabled
		field:      "approvedAccess"
		annotation: Capabilities.access.approvedAnnotation
		max:        100
		pattern:    "^(Addresses/[0-9a-f.:]{2,39}/[0-9]{1,3}|App/[a-z0-9-]{1,63}/[a-z0-9.-]{1,253}/[a-z0-9-]{1,63} [0-9]{1,12} ([A-Z]{3,7}([+][A-Z]{3,7}){0,6}|[*])( /[A-Za-z0-9._~:@+=/-]*[*]?){0,10})$"
	}

	// limits are the limits that the project's owners raised (the
	// Open_The_First_Set planning project, an-owner-raises-a-limit), a map from
	// the figure, as the ResourceQuota names it, to a whole number:
	// millicores, MiB or a count (#QuotaQuantity). The platform broker writes
	// them as it writes approvedHosts, from the same record and under the same
	// revision, and never above Cluster.claimQuota.max (HolosBroker.limits).
	// The definition holds each to that maximum too, and sets it on the
	// project's ResourceQuota. pattern is a figure's name.
	limits: {
		field:   "limits"
		pattern: "^[a-z0-9./-]{1,253}$"
	}

	// maxOwners is the most owners a root lists, and maxMembers the most
	// editors, and the most viewers, which are the console's limits: the
	// kubectl identity ClusterRole names each owner and editor, and a
	// GroupMembership lists each person.
	maxOwners:  64
	maxMembers: 200

	// emailPattern is a member's email, as a ProjectClaim's member's key
	// (#Email, projects/projects.cue): lower case, since Keycloak keeps
	// every email in lower case.
	emailPattern: "^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$"

	// namePattern, minName and maxName are what a root's name may be, a
	// ProjectClaim's (#Name, projects/projects.cue), since it becomes the
	// namespace and the segment of the Keycloak group's path.
	namePattern: "^[a-z0-9]+(-[a-z0-9]+)*$"
	minName:     2
	maxName:     54

	// prefixes are the prefixes no root's name may begin with, as no
	// claim's may (Projects.#Unreserved): kube-, <slug>- and project-.
	prefixes: ["kube-", "\(Brand.slug)-", "project-"]

	// reserved are the static names no root may take, sorted: every name
	// no ProjectClaim may take (Projects.reserved: the components, the
	// platform's namespaces, Quay's organizations and superusers, this
	// cluster's people, the atespaces and the hosts the platform keeps), and
	// every ProjectClaim of the collection, whichever cluster it selects.
	// Admission cannot look up a live Namespace, so a root of the name of
	// a namespace made some other way, such as an App's, is refused by
	// kro-child-guard when KRO applies the Namespace, as a condition on the
	// root.
	reserved: list.SortStrings([for N, _ in {
		for N, _ in Projects.reserved {(N): true}
		for N, _ in projects {(N): true}
	} {N}])

	// createMetadata are the only label and annotation keys a root may be
	// created with: none of KRO's own, which would make it look reconciled,
	// and no finalizer or owner reference, which would hold it or tie its
	// deletion to another object's. kubectl apply's own annotation is the
	// one key.
	createMetadata: {
		labels: []
		annotations: ["kubectl.kubernetes.io/last-applied-configuration", createdFor]
	}

	// createdFor is the annotation of the person a root was created for,
	// by email: the root's first owner. A root the platform broker creates
	// as itself, where the cluster has no constrained impersonation
	// (fallback), must carry it, and a root that carries it at all must
	// name its first owner.
	createdFor: "console.holos.run/created-for"

	// fallback is whether the platform broker may create a root as itself,
	// for the person createdFor names: only on a cluster with no
	// constrained impersonation, where the first-write Backend cannot write
	// as the person (Cluster.constrainedImpersonation). The audit log names
	// the broker for such a claim, not the person.
	fallback: !Cluster.constrainedImpersonation

	// sites is what a root renders for static sites (HolosAPI.staticSites),
	// where the cluster has them, and nothing elsewhere
	// (Platform_Broker_Agent interview Q8: a root needs no Substrate). The
	// names are HolosAPI.staticSites.#Project's, a ProjectClaim's: a root's
	// name is no claim's (project-root-names).
	//
	// leaving is a cluster that runs holos-api without static sites. A root
	// made while it had them still has these children, and KRO takes them
	// away once the definition no longer names them, so KRO's role and guard
	// keep the kinds, to delete one and to write none. A root whose orphan KRO
	// may not delete leaves ACTIVE, and is never deleted itself. owned is
	// either: where KRO has a right to the children at all.
	sites: {
		enabled: ProjectRoot.enabled && HolosAPI.staticSites.installed
		leaving: ProjectRoot.enabled && HolosAPI.pinned && !HolosAPI.staticSites.installed
		owned:   enabled || leaving
		// certificatePolicy names the one CertificateRequestPolicy that
		// approves every root's wildcard, and nothing but such a wildcard. A
		// ProjectClaim has a policy of its own, which Argo CD writes from
		// git. One for each root would have KRO write a cluster-scoped
		// policy and a ClusterRoleBinding.
		certificatePolicy: "sites-console-projects"
		// owners and editors are the atespace's policy, for a root of name
		// %s: Substrate requires an owner, and the project's ate-client is
		// a ProjectClaim's, which a root's namespace does not have.
		owners: ["user:system:serviceaccount:%s:ate-client"]
		editors: [HolosAPI.staticSites.by.principal]
	}

	// orderAnnotation is the prefix of the annotations that order a child
	// after another it does not name by a field, as the Claim's
	// (components/project/app.cue, kro.order): KRO orders by references and
	// has no dependsOn.
	orderAnnotation: "console.holos.run/after-"

	// The policies of the console-project-root component.
	policies: {
		// writers holds who creates, changes and deletes a root.
		writers: "project-root-writers"
		// names holds what a root's name may be.
		names: "project-root-names"
		// configMap lets only KRO write the ConfigMap project in a namespace
		// that carries a root.
		configMap: "project-root-configmap-guard"
		// released refuses the writes of people, and of ServiceAccounts
		// they could hold a token of, in a released root's namespace.
		released: "project-root-released"
		// pairing lets a person write a contract kind in a root's namespace
		// only as one of its owners.
		pairing: "project-root-pairing"
		// binding holds a delegated write to the one object its record
		// names.
		binding: "project-root-binding"
		// applications holds an Application outside Argo CD's namespace to
		// the AppProject of the project whose namespace it is in, and to plain
		// manifests.
		applications: "project-root-applications"
		// gitWrites refuses Argo CD's write of a kind marked for git in the
		// namespace of a released root.
		gitWrites: "project-root-git-writes"
	}
}

// DelegatedWrites names the accounts and the groups the delegated writes are
// made with (the Delegated_Writes planning project, sections 4, 5 and 7),
// which the project root's policies and children name, and the constrained
// grants of the two impersonators. The authenticator makes the two
// impersonator accounts where the cluster turns delegated writes on
// (components/holos-authenticator), and the platform broker its own; where
// an account does not exist, a policy that admits it admits nobody, and a
// binding to it grants nobody anything.
DelegatedWrites: {
	// writes is the writes Backend's impersonator account, which may name a
	// project's owners in its owner group, by the identity grant each root
	// renders (ProjectRoot.names.identityRole), aggregated into
	// roles.writesIdentity, and act as them on the contract kinds alone, in
	// the root's namespace alone (roles.writesContracts).
	writes: username: "system:serviceaccount:\(PlatformAuthenticator.namespace):\(PlatformAuthenticator.delegatedWrites.writes.impersonator)"

	// firstWrite is the first-write Backend's impersonator account, which
	// may name any person in the claimers group and only create a root.
	firstWrite: username: "system:serviceaccount:\(PlatformAuthenticator.namespace):\(PlatformAuthenticator.delegatedWrites.firstWrite.impersonator)"

	// claimers is the one group the first-write Backend forwards, as the
	// impersonated person carries it: who may create a root, as themselves,
	// first owner. It is the group a first-write record carries,
	// ClaimersGroup of holos-run/api's delegation package, /projects/claimers,
	// with the groups prefix. It has two path segments where a project
	// role's group has four, so no project's group is ever it. It exists
	// only as a name the Backend forwards, never a Keycloak group.
	claimers: "\(PlatformAuthenticator.groupsPrefix)/projects/claimers"

	// ownerGroup is the group of a project's owners as a record carries it,
	// OwnerGroup of the delegation package, /projects/<project>/roles/owner,
	// with the groups prefix: the one group the writes Backend forwards for
	// a project, by a GroupGrant <project>.delegated-writes
	// (components/project/app_admission.cue).
	#ownerGroup: {
		project: string
		out:     "\(PlatformAuthenticator.groupsPrefix)/projects/\(project)/roles/owner"
	}

	// nobody is the one entry of the writes Backend's own
	// groupMapping.anyOf: a group no record carries and no binding names.
	// The list must never be empty, which would forward every group a
	// record names, /platform/owners included (interview Q4), and the
	// project owner groups come only from GroupGrants, which widen a
	// non-empty list alone.
	nobody: "\(PlatformAuthenticator.groupsPrefix)/platform/delegated/nobody"

	// broker is the platform broker's own account, which alone changes a
	// root's owners and ownersRevision, as itself
	// (owners-kept-in-step-by-signed-changes).
	broker: {
		namespace: "holos-broker"
		name:      "holos-broker"
		username:  "system:serviceaccount:\(namespace):\(name)"
		// labels select the broker's pods, the only pods the two Backends'
		// NetworkPolicies admit (components/holos-authenticator). The
		// platform broker's component must label its pods so.
		labels: "app.kubernetes.io/name": "holos-broker"
	}

	// extras are the keys of the impersonation extras the writes Backend
	// sends, which tie a request to the one object its record names
	// (interview Q13, admission-policies-for-pairing-and-binding). The
	// identity grant lets the writes account set them. claims are the
	// record's claims each is read from, the delegation package's
	// ClaimProject, ClaimKind, ClaimName and ClaimRequestID, which each
	// Backend's oidc.extra maps (components/holos-authenticator).
	extras: [for K, _ in claims {K}]
	claims: {
		"delegated.holos.run/project":    "holos_project"
		"delegated.holos.run/kind":       "holos_kind"
		"delegated.holos.run/name":       "holos_name"
		"delegated.holos.run/request-id": "holos_request_id"
	}

	// roles are the ClusterRoles of the two impersonators' constrained
	// grants (constrained-grants-for-the-two-impersonators), which the
	// console-project-root component renders and binds:
	//
	//   - writesIdentity is the writes account's identity grant on the whole
	//     cluster, a ClusterRole that aggregates every root's identity role
	//     (ProjectRoot.names.identityRole) by identityLabel, bound to the
	//     writes account. A root's identity role is a child KRO writes and
	//     binds nothing itself, so KRO needs no bind on it, and a root's
	//     owners reach the writes account's identity grant only while the
	//     root lists them.
	//   - writesContracts is the writes account's action grant, the
	//     constrained verbs impersonate-on:user-info:<verb> on each contract
	//     kind (Contracts), which each root binds to the writes account in
	//     its own namespace alone (ProjectRoot.names.writesBinding).
	//   - firstWrite is the first-write account's grant, identity and action
	//     in one ClusterRole: any user, the claimers group and the extras,
	//     and impersonate-on:user-info:create on the ProjectRoot alone.
	//   - claimer is what a person in the claimers group may do as
	//     themselves, impersonated: create a ProjectRoot, which
	//     project-root-writers holds to one whose first owner they are.
	roles: {
		writesIdentity:  "delegated-writes-identity"
		writesContracts: "delegated-writes-contracts"
		firstWrite:      "delegated-first-write"
		claimer:         "project-root-claimer"
		// brokerOwners lets the platform broker read every root, change
		// its owners, as itself, when it applies an owner-change record
		// (owners-kept-in-step-by-signed-changes), and its release fields,
		// and delete it once its hold ended (release-and-the-hold). RBAC
		// cannot grant one field: project-root-writers lets the broker
		// change the owners and ownersRevision alone, and only upward, and
		// the release fields.
		brokerOwners: "project-root-broker-owners"
	}

	// identityLabel is the label by which roles.writesIdentity aggregates
	// each root's identity role. kro-child-guard lets KRO put it on a
	// root's identity role alone (components/kro).
	identityLabel: "console.holos.run/aggregate-to-delegated-writes-identity"

	// verbs are the request verbs the writes account may make as an owner
	// on a contract kind, each granted as impersonate-on:user-info:<verb>,
	// since constrained impersonation has no wildcard: create, get, patch,
	// which server-side apply sends, and delete (interview Q8).
	verbs: ["create", "get", "patch", "delete"]

	// deleters are the groups whose members may delete a root, beside the
	// broker: the site's owners, and system:masters, the cluster's
	// break-glass credential. Deleting a root deletes its namespace and
	// everything in it.
	deleters: [(PlatformAuthenticator.#Group & {claim: Keycloak.groups.owners.path}).out, "system:masters"]
}

// Contracts are the contract kinds of the platform (Platform_Broker, section
// 3): namespaced kinds that a distro package ships, a CRD with its
// controller or a KRO definition, whose instances a project's owners write
// and the platform broker writes for them as the person who asked
// (Delegated_Writes, interview Q8). A component declares each kind it
// ships, on a cluster that serves it, by its resource in its API group,
// with the ClusterRole that aggregates its write into admin: an impersonated
// owner is authorized as themselves, so a contract kind that admin does not
// write is refused even with the writes account's grant
// (DelegatedWrites.roles.writesContracts). Nothing but these kinds is
// delegated: a ConfigMap, a Secret or a RoleBinding in a project's
// namespace is not.
//
// git is the package's mark that Argo CD may write the kind in a project's
// namespace, from a repository of the project's owners (ProjectRoot.git).
// Argo CD writes as its own account, which holds every right, and not as a
// person, so a package marks only a kind that lets its writer do nothing the
// project's owners may not do themselves. A kind whose webhook asks what its
// writer may do is not one.
//
// platforms says that the platform writes objects of the kind in a project too, as
// KRO does with those that close a project's namespace from its start. The pairing
// policy then passes a create while the namespace has no ConfigMap project, which
// KRO writes in the same step (project-root-pairing).
Contracts: [KIND=string]: {
	kind:      KIND
	group:     string
	resource:  string
	adminRole: string
	git:       bool | *false
	platforms: bool | *false
}

// GitKinds are the kinds that Argo CD may write in a project's namespace from
// a repository of the project's owners (ProjectRoot.git), by
// <group>/<resource>: the contract kinds their packages mark, and, where the
// cluster names project repositories, what an app is made of. Argo CD holds
// every right on the cluster, so each is one that the project's owners write
// themselves, and whose writer gets nothing past that:
//
//   - A Deployment runs pods in the project's namespace, under the same Pod
//     Security level, quota and admission as one the owners write with kubectl.
//   - So does a CronJob, whose rules hold its pods and how often it starts.
//   - The capabilities' kinds: the policies of their capability and its limits
//     judge the object and the namespace it is in, whoever writes it, and their
//     controller acts with its own account and in the project alone.
//   - A Service, a ConfigMap and a ServiceAccount: the editors write them with
//     kubectl. The policies project-app-objects and project-platform-accounts
//     (components/console-project-root/app_objects.cue) hold Argo CD and the
//     people alike: none of them writes an object of the platform's, opens a
//     Service to the outside or gives a ServiceAccount rights by a name.
//
// A kind here is not a contract kind for that: the console writes only
// Contracts, and only an owner may write those, where an editor writes these.
GitKinds: [KEY=string]: {
	group:    string
	resource: string
	kind:     string
	_key:     KEY & "\(group)/\(resource)"
}
for C in Contracts if C.git {
	GitKinds: "\(C.group)/\(C.resource)": {group: C.group, resource: C.resource, kind: C.kind}
}
if ProjectRoot.git.enabled {
	GitKinds: "apps/deployments": {group: "apps", resource: "deployments", kind: "Deployment"}
	GitKinds: "/services": {group: "", resource: "services", kind: "Service"}
	GitKinds: "/configmaps": {group: "", resource: "configmaps", kind: "ConfigMap"}
	GitKinds: "/serviceaccounts": {group: "", resource: "serviceaccounts", kind: "ServiceAccount"}
	// Only where its rules are (components/provides-labels/scheduled-jobs.cue).
	if Cluster.providers.holosAPI.capabilities["scheduled-jobs"] != _|_ {
		GitKinds: "batch/cronjobs": {group: "batch", resource: "cronjobs", kind: "CronJob"}
	}
	if Capabilities.enabled for ID, K in {
		workloads: {resource: "workloads", kind: "Workload"}
		databases: {resource: "databases", kind: "Database"}
		caches: {resource: "caches", kind: "Cache"}
		buckets: {resource: "buckets", kind: "Bucket"}
		"search-indexes": {resource: "searchindexes", kind: "SearchIndex"}
		"model-access": {resource: "modelaccesses", kind: "ModelAccess"}
	} if Cluster.capabilities.offered[ID] != _|_ {
		GitKinds: "\(Capabilities.group)/\(K.resource)": K & {group: Capabilities.group}
	}
}
