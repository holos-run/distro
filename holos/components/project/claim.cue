package holos

import (
	"encoding/json"
	"list"
	"strings"

)

// #ClaimRender renders every object of one claim from three things: its name
// and its claim (#Project), its members as the people resolve them, and the
// cluster's data (Cluster, and the platform's definitions in components/). The
// project component (components/project) gives it a claim of the collection,
// projects.<claim>, and its tasks are that component's tasks.
//
// Every string of the claim's objects that holds its name or an owner is built
// here from name and members alone. What a claim's render reads from beyond the claim, its
// members and the cluster is passed in as an input, and listed:
//
//   - members: each member's username, email and account, resolved against
//     the realm's people and the people collection, and whether they are one
//     of the site's owners (platform) or in the collection by their own
//     selector (person), which decides whether the claim renders their User;
//   - manifests: the claim's own manifests (projectManifests, manifests.cue),
//     copied into its own directory, checked against the platform's objects,
//     and read for its route's Service selector.
//
// The checks that compare a claim with the rest of the collection, such as
// claimNames, claimMembers and Projects.#Unreserved, stay with the project
// component, which folds them into the name it passes here.
//
// components/project says what a claim stands for.
//
// It is in the project component's own directory, which only that component
// loads, as the render was before. In components/, which every component
// loads, it broke the render of others with holos v0.106.0, whose CUE is
// v0.15: a let that a file there does not use, such as one in a branch of
// this definition no instance takes, left keycloak-realm's interpolations
// non-concrete on treasury, though cue export of the same instance was right.
#ClaimRender: {
	// name is the claim's name, already checked, and claim the claim.
	name:  string
	claim: _
	// members are the claim's members by role (#ProjectRoles) and then email,
	// each with username, email, platform, person and account (Members,
	// components/project).
	members: {[string]: [string]: _}
	// manifests are the claim's own manifests by key, as above.
	manifests: {...}
	let NAME = name
	let P = claim

	// MaxGrantTo is the most to entries the ReferenceGrant CRD takes (maxItems in
	// holos-controller's security.holos.run_referencegrants.yaml), so the claim's
	// grant fails the render rather than the sync.
	let MaxGrantTo = 16

	// Figures are the claim's ResourceQuota figures on this cluster: what it
	// asks for (#Project.quota), and the cluster's default for each figure it
	// leaves out (#Cluster.claimQuota.default), as claimQuotaFigures
	// (collections.cue) has them. claimQuotas, which the project component
	// folds into the name, caps them.
	let Figures = {
		for K, V in Cluster.claimQuota.default {
			if P.quota[K] != _|_ {(K): P.quota[K]}
			if P.quota[K] == _|_ {(K): V}
		}
	}

	// Labels mark everything the claim renders as the project's.
	let Labels = {"holos.run/project": NAME}

	// ClaimWave is past the last wave of the cluster's platform
	// components (clusterWaves, registry.cue).
	let ClaimWave = clusterWaves[Cluster.name].last + 1

	// Groups are the Keycloak groups of the roles (#ProjectRoleGroupPath),
	// each with its Group resource's name, the path after projects/ with
	// dashes, and subject, the Kubernetes group holos-authenticator forwards
	// its claim as (PlatformAuthenticator.#Group), which a RoleBinding names.
	let Groups = {
		for ROLE in #ProjectRoles {
			let G = #ProjectRoleGroupPath & {project: NAME, role: ROLE}
			(ROLE): G & {
				resource: "\(NAME)-roles-\(ROLE)"
				subject: (PlatformAuthenticator.#Group & {claim: G.claim}).out
			}
		}
	}

	// ClaimUsers are the members whose User is the claim's, by username: everyone
	// but the site's owners and the people the cluster has by their own selector,
	// whose User is keycloak-realm's. Someone in two roles is one entry.
	let ClaimUsers = {
		for MEMBERS in members for O in MEMBERS if !O.platform if !O.person {
			(O.username): O
		}
	}

	// ShimAtespace is the claim's atespace on the Substrate shim
	// (AteGateway.claimed), on a cluster that serves it (AteGateway.servesClaims);
	// on any other it has no entry there and is read nowhere. An atespace is an
	// object in Substrate's API, not in Kubernetes: the Job below makes it, and,
	// where the platform controller's pin gate is on, an Atespace it reconciles
	// too (PlatformController.atespaces).
	// What can be is rendered beside the claim's other objects: the shim's half of
	// the atespace, in substrate-shim and ate-system, stays in this component's
	// Application.
	// Between Applications that already exist, each syncing on its own, a broken
	// claim holds back only its own (interview Q66). During a root sync, which
	// walks the waves, it holds back the wave after it too, as any component does.
	//
	// No pool is named anywhere: an actor runs on the platform's gVisor pool
	// (Substrate.workerPool) unless its template says otherwise, so the claim
	// needs no reference to it, and a project cannot have a pool of its own,
	// since a pool's workers need the privileged Pod Security level.
	let ShimAtespace = AteGateway.#Claimed & {name: NAME}
	let S = Substrate
	let AG = AteGateway

	// HolosAPIEdits is whether the server of the static sites, holos-api or a
	// site directory's own (HolosAPI.staticSites.by), edits the claim's atespace
	// (HolosAPI.atespaces).
	let HolosAPIEdits = HolosAPI.atespaces[NAME] != _|_

	// WorkloadsEdit is whether capabilities-controller makes the claim's
	// workloads (Capabilities.atespaces), and so edits its atespace too.
	let WorkloadsEdit = Capabilities.atespaces[NAME] != _|_

	// GuardedActors are the names of the actors that are reached through a
	// sign-in, or not at all, so the claim's rule on the shim leaves them out.
	let GuardedActors = [
		if HolosAPIEdits for H in HolosAPI.staticSites.by.hosts {H},
		if WorkloadsEdit for H in Capabilities.shim.hosts {H},
	]

	// Zone is the claim's zone on the ingress Gateway, *.<project>.<domain>
	// (IngressGateway.#Claim), which every claim has.
	let IG = IngressGateway
	let Zone = IG.#Claim & {name: NAME}

	// RP is the names of a claim's route's sign-in proxy (ClaimRoute.proxy).
	let RP = ClaimRoute.proxy

	// Source is where the cluster syncs from and the keys it requires
	// (Sync, components/promotion.cue), the claim's AppProject and Application
	// as the platform's.
	let Source = Sync

	// KeycloakKinds are the kinds of keycloak.holos.run the claim's namespace
	// may make in the realm (the ReferenceGrant, below): the claim's own Group,
	// User and GroupMembership, and Client, which its route's sign-in makes
	// (Route, below). On every claim, route or none, so a claim that adds one
	// changes nothing in the realm's namespace.

	// AllowedKinds are what the claim's AppProject allows, by kind with its
	// group (AppProject, below): the kinds of the claim's own manifests,
	// #ProjectKinds, without one whose capability the cluster does not offer, or offers with no provider; and
	// ReplicaSet and Pod, #ProjectVisibleKinds, so that Argo
	// CD shows a workload's pods.
	let AllowedKinds = {
		for K, V in #ProjectKinds
		let Offered = [
			if V.capability == _|_ {true},
			if Cluster.providers.holosAPI.capabilities[V.capability] != _|_ {true},
			if Capabilities.enabled if Cluster.capabilities.offered[V.capability] != _|_ {Cluster.capabilities.offered[V.capability].provider != "none"},
			false,
		][0]
		if Offered {
			(K): group: V.group
		}
		for K, V in #ProjectVisibleKinds {(K): V}
	}

	// GroupAttribute is among them on every claim, opted in to Temporal or
	// not: a claim's Temporal roles name the Instance too (Temporal, below),
	// and a claim that opts out still needs the grant while the controller's
	// finalizer removes its values from the realm, in the same sync that
	// removes the GroupAttributes. Owners cannot make one: the admin
	// ClusterRole has no write verb on holos-controller's kinds and the
	// claim's AppProject refuses them.
	let KeycloakKinds = ["Group", "User", "GroupMembership", "Client", "GroupAttribute"]

	// ProjectClient is the ServiceAccount the claim makes in its namespace, the
	// one principal of the atespace's access policy. A token for it owns this
	// atespace and nothing else, so an owner of the project, who may mint one,
	// gets no more than the claim gave them.
	let ProjectClient = "system:serviceaccount:\(NAME):\(S.client.serviceAccount)"

	// SetupDir is where the Job's pod has its credential (#AteAPIJob).
	let SetupDir = S.atespaceSetup.dir

	// SetupScript calls the two RPCs kubectl ate create atespace and kubectl ate
	// create access-policy do. grpcurl exits with 64 plus a call's gRPC status
	// code, so 70 is AlreadyExists: each call succeeds once, and on every later
	// sync of the claim changes nothing. That is also why a policy changed through
	// the API, by the atespace's owner or the platform's, stays as it was, and why
	// a claim on the name of an atespace Substrate already has inherits it, with
	// its actors and whatever policy it has, which may not bind ProjectClient
	// (README.md, Projects). Anything else fails the Job, and with it the sync.
	let SetupScript = """
		set -eu
		ATE_TOKEN=$(cat \(SetupDir)/token)
		export ATE_TOKEN

		call() {
		  status=0
		  grpcurl -cacert \(SetupDir)/ca.pem -max-time 30 \\
		    -expand-headers -H 'authorization: Bearer ${ATE_TOKEN}' \\
		    -d "$2" \(S.api.host):\(S.api.port) \(S.api.service)/"$1" || status=$?
		  case "$status" in
		  0) echo "$1: created" ;;
		  70) echo "$1: already exists" ;;
		  *) exit "$status" ;;
		  esac
		}

		call CreateAtespace '\(json.Marshal({atespace: metadata: name: NAME}))'
		call CreateAtespaceAccessPolicy '\(json.Marshal(SetupPolicy))'
		"""

	// SetupPolicy is the CreateAtespaceAccessPolicy request: a policy's name is
	// always default, and its members are principals as kubectl ate's manifests
	// write them, with the user: prefix. ProjectClient owns the atespace.
	let SetupPolicy = {
		atespace: name: NAME
		accessPolicy: {
			metadata: name: "default"
			bindings: [{
				role: "owner"
				members: ["user:\(ProjectClient)"]
			}]
		}
	}

	// OwnManifests are the claim's own manifests, the plain YAML in
	// projects/<claim>/ (projectManifests, manifests.cue), as resources of the
	// claim's own directory, each in the claim's namespace whether it names it or
	// not. claimManifests, folded into NAME, has already refused a kind off
	// #ProjectKinds, another namespace and the ConfigMap project, so what is left
	// is what the claim's AppProject allows. Each object is unified with
	// #Resources' schema for its kind, where there is one, so a field the kind
	// does not have fails the render at <kind>.<name>.
	//
	// An object may not have the kind and name of one this component renders into
	// the namespace for the platform's Application (PlatformResources), such as
	// the ServiceAccount ate-client: two Applications would take turns at it. One
	// that does fails the render with a sentence naming the file, as the name it
	// would have. Nor may a workload pass for one of them (Impersonation, below).
	let OwnManifests = {
		for KEY, M in manifests {
			let KIND = M.object.kind
			let OBJ = M.object.metadata.name
			(KIND): (OBJ): M.object & {metadata: namespace: NAME}
			if PlatformResources[KIND] != _|_ {
				if PlatformResources[KIND][OBJ] != _|_ {
					if PlatformResources[KIND][OBJ].metadata.namespace == NAME {
						(KIND): (OBJ): metadata: name: "\(M.file): \(KIND) \(OBJ) is the platform's, which project-\(NAME) renders into the namespace \(NAME); give yours another name"
					}
				}
			}
			if len(Impersonation[KEY]) > 0 {
				(KIND): (OBJ): metadata: name: strings.Join(Impersonation[KEY], "; ")
			}
		}
	}

	// Impersonation are the claim's own workloads that would pass for an object
	// of PlatformResources in the namespace, by the manifest's key: one that runs
	// as the ServiceAccount ate-client, or whose pods carry the labels one of their selectors selects
	// (#ManifestImpersonation, manifests.cue). Each fails the render with the
	// sentence as the object's name, as above. The route's policy
	// in front of the workload (ClaimRoute.upstreamPolicy) is left out: it selects
	// the claim's own pods, by its Service's selector, on purpose.
	let Impersonation = (#ManifestImpersonation & {
		claim:       NAME
		owner:       "project-\(NAME)"
		"manifests": manifests
		objects: [
			for K, OS in PlatformResources for N, O in OS
			if !(K == "AuthorizationPolicy" && N == ClaimRoute.upstreamPolicy) {kind: K, name: N, object: O},
		]
	}).problems

	// Quota is the claim's ResourceQuota on this cluster: its figures
	// (claimQuotaFigures, collections.cue), the cluster's default for each the
	// claim leaves out, which claimQuotas, folded into NAME, has capped. Its name
	// is what Kubernetes' message names when a pod would take the namespace past
	// it, "exceeded quota: platform-quota-ask-site-owners, requested: ...,
	// used: ..., limited: ...", so it says whose the quota is and whom to ask.
	// It is one name whether or not the claim asks for figures, so asking never
	// replaces the object; its holos.run/description annotation says which the
	// figures are, the platform's default or the claim's, and holos.run/ask the
	// cap and the site's owners.
	let Quota = {
		let C = Cluster.claimQuota
		let ROOM = "The figures have room for one restore of a database on top, which nothing else may use (holos.run/restore-room).\(Capabilities.access.waypoint.roomSays)"
		let OWNERS = strings.Join([for E, _ in Cluster.site.owners {E}], ", ")
		name:    "platform-quota-ask-site-owners"
		figures: Figures
		// limits are the figures as spec.hard, with the room for one restore on
		// top, and room that room (#QuotaHard, clusters.cue).
		limits: #QuotaHard & {"figures": figures, restore: C.restore, waypoint: Capabilities.access.waypoint.room}
		containerDefaults: C.containerDefaults
		if len(P.quota) == 0 {
			description: "The platform's default quota for claim \(NAME) on cluster \(Cluster.name) (claimQuota.default, clusters.cue). \(ROOM)"
		}
		if len(P.quota) > 0 {
			description: "The quota claim \(NAME) asks for on cluster \(Cluster.name) (quota, projects/\(NAME).cue), with the platform's default for each figure it leaves out (claimQuota.default, clusters.cue). \(ROOM)"
		}
		ask: "A claim's owner may ask for other figures with quota in projects/\(NAME).cue, up to \(strings.Join([for K, V in C.max {"\(K) \(V)"}], ", ")) on cluster \(Cluster.name) (claimQuota.max, clusters.cue); for more, ask the owners of site \(Cluster.site.name): \(OWNERS)."
	}

	// Directory is the project's own directory in deploy/ (#ProjectDirectory),
	// which its Application syncs, written by the project- tasks. It holds only what this
	// component renders: a file put there by
	// hand is in no render's manifest (deploy/holos.manifest.json), so render.sh
	// and CI fail the pull request that committed it.
	let Directory = (#ProjectDirectory & {project: NAME}).path

	// PlatformResources are everything the claim renders into the platform's
	// Application, project-<claim>, written by the unprefixed tasks.
	PlatformResources=platform: #Resources & {
		// The namespace, named for the project, which is its one namespace.
		// In the mesh, as hello's is: the project's workloads talk to each
		// other and to the gateway over ztunnel's mutual TLS.
		Namespace: (NAME): metadata: {
			labels: Istio.ambient & Labels
			annotations: {
				"argocd.argoproj.io/sync-wave": "-3"
				// Everything the project has goes with its namespace, so Argo
				// CD neither prunes nor deletes it: it goes by hand alone
				// (README.md, Removing a project).
				"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				if P.displayName != _|_ {"holos.run/display-name": P.displayName}
				if P.description != _|_ {"holos.run/description": P.description}
				if P.production != _|_ {(Production.annotation): (Production.#Request & {in: P.production}).out}
			}
		}

		// The namespace's quota and the container defaults that let a pod
		// with no requests in under it (Quota, above). Each figure is written
		// as the API server writes it back (#QuotaQuantity, clusters.cue).
		// They sync in waves ahead of everything else this Application
		// renders: the namespace (-3), then the LimitRange (-2), then the
		// ResourceQuota (-1), so no pod is admitted under the quota without
		// the defaults that let it in. Neither is on the
		// claim's list of kinds (#ProjectKinds, manifests.cue), and the admin
		// ClusterRole the owners hold may read them and not change them, so
		// only this Application writes them.
		ResourceQuota: (Quota.name): {
			metadata: {
				namespace: NAME
				labels:    Labels
				annotations: {
					"argocd.argoproj.io/sync-wave": "-1"
					"holos.run/description":        Quota.description
					"holos.run/ask":                Quota.ask
					"holos.run/restore-room":       Quota.limits.room
					if Capabilities.access.waypoint.enabled {
						(Capabilities.access.waypoint.roomAnnotation): Quota.limits.waypointRoom
					}
				}
			}
			spec: hard: Quota.limits.hard
		}
		LimitRange: "platform-default": {
			metadata: {
				namespace: NAME
				labels:    Labels
				annotations: {
					"argocd.argoproj.io/sync-wave": "-2"
					"holos.run/description":        "The platform's defaults for a container in claim \(NAME) that states no requests or no memory limit (claimQuota.containerDefaults, clusters.cue)."
				}
			}
			spec: limits: [{
				type: "Container"
				defaultRequest: {
					cpu: (#QuotaQuantity & {figure: "requests.cpu", in: Quota.containerDefaults.request.cpu}).canonical
					memory: (#QuotaQuantity & {figure: "requests.memory", in: Quota.containerDefaults.request.memory}).canonical
				}
				default: memory: (#QuotaQuantity & {figure: "limits.memory", in: Quota.containerDefaults.limit.memory}).canonical
			}]
		}

		// The owner, editor and viewer groups, at
		// /projects/<project>/roles/<role>. holos-controller makes the
		// parents, /projects, /projects/<project> and its roles, as it
		// walks a path, so they have no resources of their own; deleting a
		// Group deletes only its own group, and leaves the parents in the
		// realm (README.md, Removing a project). The owner and editor
		// groups are bound in the namespace (#ProjectBoundRoles), and the viewer
		// group where the cluster has ProjectViewer; each syncs a Quay team. Their
		// members are the claim's, below, and whoever was added in Keycloak
		// by hand, whom the claim leaves alone.
		for ROLE, G in Groups {
			Group: (G.resource): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					path:        G.path
					instanceRef: PlatformController.instance
				}
			}
		}

		// Each member's user (ClaimUsers), unless they are one of the
		// site's owners or in the people collection on this cluster by
		// their own selector, whose User is keycloak-realm's:
		// holos-controller finds a member by email, so the membership needs
		// no User of the claim's. The name is the person's, from the people
		// collection, so Keycloak's profile form never stops their first
		// login. The password is the one keycloak-realm generates for them in
		// keycloak, seabank-user-<username>, which the claim's
		// ReferenceGrant, below, lets this User read; the controller sets
		// it when it makes or adopts the user and whenever the Secret
		// changes, as on a rebuild, so a password the person changes
		// themselves lasts until then, or until another User adopts them.
		// A person who names an upstream identity provider has no password
		// and is linked to the provider instead (Projects.accounts). adopt, because one person may be in
		// several projects, each with its own resource for them, and
		// Orphan, because a person is not a project's to delete: removing a
		// claim, or one of its members, leaves the user and their password
		// in the realm, and takes them only out of the group.
		for O in ClaimUsers {
			User: (O.username): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					email:       O.email
					username:    O.username
					firstName:   O.account.firstName
					lastName:    O.account.lastName
					instanceRef: PlatformController.instance
					if O.account.secret != _|_ {
						passwordSecretRef: {
							namespace: Keycloak.namespace
							name:      O.account.secret
						}
					}
					if O.account.identityProvider != _|_ {
						identityProviderLink: O.account.identityProvider
					}
					adopt:          true
					deletionPolicy: "Orphan"
				}
			}
		}

		// The members in their role's group. The owner group's membership
		// always renders and needs at least one member, so a claim with no
		// owners fails the render rather than make a project nobody may use.
		// An editor or viewer role nobody is named in renders none, so a
		// claim that sets neither map renders as it did. Emptying a map
		// removes the resource, and the controller's finalizer then takes
		// everyone it added out of the group, since deletionPolicy is unset,
		// as it does when one email leaves the map (README.md, Editors and
		// viewers).
		for ROLE, MEMBERS in members if ROLE == "owner" || len(MEMBERS) > 0 {
			GroupMembership: (Groups[ROLE].resource): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					instanceRef: PlatformController.instance
					groupRef: name: Groups[ROLE].resource
					members: [for O in MEMBERS {email: O.email}] & [_, ...]
				}
			}
		}

		// The Keycloak resources above, and the route's Client, name the Instance in keycloak, another namespace, which
		// holos-controller allows only with a ReferenceGrant there, from
		// these kinds (KeycloakKinds) in the project's namespace to that
		// one Instance. Nothing else in the namespace may create or change
		// one: the admin ClusterRole the owners hold has no write verb on
		// holos-controller's kinds (only get, list and watch on
		// GroupMemberships, which the controller's
		// groupmembership-viewer-role aggregates to view), and the
		// project's AppProject refuses them. It also lets the claim's
		// Users read their members' passwords, each Secret in keycloak by
		// its name, seabank-user-<username> (ClaimUsers): holos-controller
		// counts a grant toward a password Secret only if it names it, and
		// one with no name would reach every Secret in keycloak,
		// keycloak-admin's among them, so every entry names one. Only the
		// User reads a Secret through a grant; the other kinds in from
		// reach the Instance alone. The API server takes at most 16 to
		// entries, so a claim with more than 15 members who have a User
		// here fails the render (MaxGrantTo). Wave -1, so it exists before
		// the resources that need it: a Group reconciled first reports
		// ReferenceNotGranted until its retry. It must also outlive them:
		// their finalizers need it to reach the Instance (README.md,
		// Removing a project).
		ReferenceGrant: "project-\(NAME)": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: {
				namespace: PlatformController.instance.namespace
				labels:    Labels
				annotations: "argocd.argoproj.io/sync-wave": "-1"
			}
			spec: {
				from: [for KIND in KeycloakKinds {
					group:     "keycloak.holos.run"
					kind:      KIND
					namespace: NAME
				}]
				to: list.MaxItems(MaxGrantTo) & [
					{
						group: "keycloak.holos.run"
						kind:  "Instance"
						name:  PlatformController.instance.name
					},
					for O in ClaimUsers if O.account.secret != _|_ {
						group: ""
						kind:  "Secret"
						name:  O.account.secret
					},
				]
			}
		}

		// The platform's services that a database of the project needs, let in
		// at its instances by name (ProjectCallers, components/project-callers.cue),
		// whether or not it has a database yet.
		AuthorizationPolicy: (ProjectCallers.databases.name): {
			metadata: {
				namespace: NAME
				labels:    Labels
			}
			spec: (ProjectCallers.databases.#Spec & {namespace: NAME}).out
		}

		// The claim is closed to every other namespace (ProjectCallers.others),
		// unless the cluster still watches who calls it. What is let in, such
		// as the ingress gateway at the sign-in proxy (ClaimRoute), has a
		// policy of its own.
		if !(ProjectCallers.others.#Watched & {project: NAME}).out {
			AuthorizationPolicy: (ProjectCallers.others.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: (ProjectCallers.others.#Spec & {namespace: NAME}).out
			}
		}

		// The project's Quay organization, named for it, with a team synced
		// from each of its groups by claim, and platformowners, as every
		// organization has (Quay.ownersTeam). In the project's namespace:
		// holos-controller reads its Quay credential from its own namespace
		// whatever namespace names it, so the credential is not copied
		// here; credentialsSecretRef names the copy there, as the CRD's
		// default is the upstream name (Quay.credentials). Orphan, as demo is, so removing the claim leaves the
		// organization and its images in Quay. Team membership follows the
		// groups claim at each login, so a person added to a group joins
		// the team when they next log in to Quay. Only on a cluster that
		// runs Quay (Quay.enabled): on one whose registry is plain the
		// claim has no organization (#Cluster.registry, clusters.cue).
		if Quay.enabled {
			Organization: (NAME): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					name:           NAME
					email:          "quay+\(NAME)@\(Cluster.site.emailDomain)"
					deletionPolicy: "Orphan"
					credentialsSecretRef: name: Quay.credentials.controller
					syncedTeams: [
						{
							name:      Quay.ownersTeam
							oidcGroup: Keycloak.groups.owners.path
							role:      "admin"
						},
						for ROLE in #ProjectRoles {
							Projects.teams[ROLE] & {oidcGroup: Groups[ROLE].claim}
						},
					]
					// The image signer reads the images of a production project and puts
					// its signature beside each (Capabilities.signer). The login goes to
					// the signer's namespace, whose grant takes it.
					let Signer = Capabilities.signer
					if Signer.projects[NAME] != _|_ {
						robots: [{
							name: Signer.robot
							role: "write"
							secrets: [{
								namespace: Signer.namespace
								name: (Signer.login.#Of & {project: NAME}).name
							}]
						}]
					}
				}
			}
		}

		// The owners' and the editors' access to the namespace, and to no
		// other: each bound role's group (#ProjectBoundRoles) bound to a
		// built-in ClusterRole (#ProjectRoleAccess) by a RoleBinding here,
		// <project>-owners to ownerAccess, admin by default, and
		// <project>-editors to edit, or to view where ownerAccess is view, so
		// an editor never holds more than an owner. edit writes the
		// namespace's workloads, Services, ConfigMaps and Secrets, and
		// nothing of its RBAC, its ResourceQuota and LimitRange or the
		// Namespace. It reads the namespace's Secrets, creates pods as any of
		// its ServiceAccounts and mints their tokens, so an editor acts as
		// each of them, as an owner can: ate-client, so editors are owners of
		// the claim's atespace in effect, which the shim's policy admits them
		// to (ShimAtespace). The editor group
		// is bound whether or not the claim names an editor, as its Group
		// is made either way. So is the viewer group, to view, which
		// only reads (ProjectViewer), where the cluster turns it on.
		//
		// The subject is the group as holos-authenticator forwards it,
		// oidc:/projects/<project>/roles/<role> (PlatformAuthenticator.#Group,
		// /projects/<project>/roles/<role> before its oidcNames gate), and
		// the slash is the point. The realm writes full paths into the
		// groups claim, holos-authenticator forwards each as an
		// Impersonate-Group header, and the API server compares the header
		// with this subject character for character. A subject without the
		// slash or the prefix matches nothing: the member has no access, and
		// nothing reports it. So the subject is made from the group's claim
		// (#ProjectRoleGroupPath), the definition the authenticator's
		// allowlist is made from (#ProjectBoundGroupClaims), and
		// `grep -r /projects/<project>/roles/owner deploy/` finds both.
		let Access = #ProjectRoleAccess & {ownerAccess: P.ownerAccess}
		let BoundTo = {
			for R in #ProjectBoundRoles {(R): Access[R]}
			viewer: ProjectViewer.role
		}
		for ROLE in ProjectViewer.kubectlRoles {
			RoleBinding: "\(NAME)-\(ROLE)s": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     BoundTo[ROLE]
				}
				subjects: [{
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Group"
					name:     Groups[ROLE].subject
				}]
			}
		}

		// The Holos API's roles in the namespace, where the cluster runs
		// holos-api (HolosAPI.enabled): each of the claim's roles, viewers included, bound to
		// the API's ClusterRole of the same rank (HolosAPI.roles), capped at
		// ownerAccess (HolosAPI.#RoleOf). They grant verbs on the API's
		// virtual subresources, <resource>/api in api.holos.run, which no
		// object has, so a viewer gains nothing on the namespace itself: only
		// holos-api's access reviews read them. The subject is the group as
		// holos-authenticator forwards it (Groups), which the server's
		// review names in the same spelling (HolosAPI.oidc).
		if HolosAPI.enabled {
			let APIRole = HolosAPI.#RoleOf & {ownerAccess: P.ownerAccess}
			for ROLE in #ProjectRoles {
				RoleBinding: "\(NAME)-\(ROLE)s-holos-api": {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "ClusterRole"
						name:     HolosAPI.roles[APIRole[ROLE]]
					}
					subjects: [{
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Group"
						name:     Groups[ROLE].subject
					}]
				}
			}
		}

		// The right of each of the claim's roles to read the project's telemetry,
		// where the cluster has the reader (TelemetryReader), whatever
		// ownerAccess is, as the built-in view reads the pods' logs too. It is a
		// right on an API of the reader's alone, so a viewer gains nothing on the
		// namespace itself.
		if TelemetryReader.enabled {
			for ROLE, B in TelemetryReader.bindings {
				RoleBinding: (strings.Replace(B.name, "%s", NAME, -1)): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "ClusterRole"
						name:     B.clusterRole
					}
					subjects: [{
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Group"
						name:     Groups[ROLE].subject
					}]
				}
			}
		}

		// The right of capabilities-controller in the namespace of a claim that
		// may make workloads: to read the Secrets that a workload names, and to
		// make the ones that it has generated.
		if WorkloadsEdit {
			let C = Capabilities.controller
			RoleBinding: "\(NAME)-\(C.projectRole)": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     C.projectRole
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      C.name
					namespace: C.namespace
				}]
			}
		}

		// The right of capabilities-worker in the namespace of a claim whose
		// repositories get previews (Capabilities.previews): to make the previews
		// and their workloads. It reads no Secret there.
		if Capabilities.previews.projects[NAME] != _|_ {
			let P = Capabilities.previews
			RoleBinding: "\(NAME)-\(P.projectRole)": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     P.projectRole
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      P.serviceAccount
					namespace: P.namespace
				}]
			}
		}

		// The owners' and the editors' kubectl sign-in as objects of the
		// claim's own, where the authenticator's pin gate is on
		// (PlatformAuthenticator.groupGrants), in place of an entry in the two
		// shared lists, the Backend's groupMapping.anyOf and the
		// impersonator's resourceNames, which an object a claim renders cannot
		// append to. Only the roles with kubectl access on this cluster
		// (ProjectViewer.kubectlRoles).
		//
		// The GroupGrant adds those roles' groups' claims to the
		// Backend's allowlist, in the authenticator's namespace, which the
		// manager watches alone and a claim's owner cannot write. It is the
		// same definition the RoleBindings above bind (#ProjectRoleGroupPath).
		//
		// The ClusterRole lets the impersonator impersonate those groups and
		// their people, oidc:<email>
		// (PlatformAuthenticator.#User; oidc:<username> before its oidcNames
		// gate), by name, and nothing else; the
		// ClusterRoleBinding gives it to the impersonator. Neither list is
		// ever empty: the groups are always two names or more, and a claim with no
		// owners fails the render at its GroupMembership.
		//
		// The shared lists keep this claim's entries beside these, so turning
		// the gate on adds objects and removes none, until the pin
		// holosAuthenticator.groupGrantsOnly takes them out in a change of its
		// own (PlatformAuthenticator.groupGrants.only,
		// the-shared-entries-and-the-hook-job-removed).
		if PlatformAuthenticator.groupGrants.enabled {
			let HA = PlatformAuthenticator
			let Impersonator = "\(HA.impersonator)-project-\(NAME)"
			let BoundGroups = list.SortStrings([for ROLE in ProjectViewer.kubectlRoles {Groups[ROLE].subject}])
			GroupGrant: "project-\(NAME)": {
				metadata: {
					namespace: HA.namespace
					labels:    Labels
				}
				spec: {
					backendRef: name: HA.backend
					groups: BoundGroups
				}
			}
			ClusterRole: (Impersonator): {
				metadata: labels: Labels
				rules: [
					{
						apiGroups: [""]
						resources: ["users"]
						verbs: ["impersonate"]
						resourceNames: list.SortStrings([
							for USERNAME, EMAIL in {for ROLE in ProjectViewer.kubectlRoles for O in members[ROLE] {(O.username): O.email}} {
								(HA.#User & {username: USERNAME, email: EMAIL}).out
							},
						]) & [_, ...]
					},
					{
						apiGroups: [""]
						resources: ["groups"]
						verbs: ["impersonate"]
						resourceNames: BoundGroups
					},
				]
			}
			ClusterRoleBinding: (Impersonator): {
				metadata: labels: Labels
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     Impersonator
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      HA.impersonator
					namespace: HA.namespace
				}]
			}
		}

		// Everything of the atespace, on a cluster that serves it
		// (AteGateway.servesClaims). Elsewhere the claim is the objects
		// outside this block, which need nothing of Substrate or the shim.
		if AG.servesClaims {
			// Its pods may reach Substrate's API, whose NetworkPolicy reads
			// the label; what they may do there is the atespace's access
			// policy.
			Namespace: (NAME): metadata: labels: S.api.access

			// The principal of the atespace's access policy (ProjectClient).
			// This is not the ate-client ksa, the one in ate-system, which is a
			// global owner: only the name is the same, and kubectl ate's
			// default is what the name is for.
			ServiceAccount: (S.client.serviceAccount): metadata: {
				namespace: NAME
				labels:    Labels
			}

			// The atespace and its access policy, made through Substrate's API.
			//
			// #AteAPIJob holds where it runs, under what credential, and why,
			// and what a failure does. This one runs on every sync of the
			// claim, and the ServiceAccount in the policy need not exist yet.
			// Not where the claim's Atespace alone makes them
			// (PlatformController.atespaces.only). A finished hook Job is outside
			// the comparison and the prune, so the last one each claim ran stays
			// in Substrate's namespace until it is deleted by hand (README.md,
			// Checking a project).
			if !PlatformController.atespaces.only {
				Job: "atespace-\(NAME)": (#AteAPIJob & {
					labels: Labels
					script: SetupScript
				}).job
			}

			// The atespace and its access policy as an Atespace, which the
			// platform controller reconciles, where the pin gate is on
			// (PlatformController.atespaces): the policy's owner is
			// ProjectClient, as SetupPolicy has it. The controller creates
			// the atespace or adopts the one the Job made, adds a binding the
			// spec names that is missing, and leaves what an owner added. In
			// Substrate's namespace, which a claim's owner cannot write, since an
			// Atespace there acts with Substrate's global owner. Orphan: removing
			// a CUE claim leaves the atespace and its actors, as it does today.
			//
			// The Job above stays beside it until the Atespace is verified
			// Ready on the cluster, and leaves the render with the pin
			// holosController.atespacesOnly, set in a change of its own
			// (the-shared-entries-and-the-hook-job-removed). While both run they
			// agree on the policy, so neither undoes the other: the Job makes
			// the policy once, and the controller adds a missing binding and
			// leaves the rest.
			if PlatformController.atespaces.enabled {
				Atespace: (NAME): {
					metadata: {
						namespace: PlatformController.atespaces.namespace
						labels:    Labels
					}
					spec: {
						owners: ["user:\(ProjectClient)"]
						// holos-api's ServiceAccount where the cluster has static
						// sites (HolosAPI.atespaces), and capabilities-controller's
						// too, where the claim may make workloads.
						if HolosAPIEdits || WorkloadsEdit {
							editors: [
								if HolosAPIEdits {HolosAPI.staticSites.by.principal},
								if WorkloadsEdit {Capabilities.controller.principal},
							]
						}

						// The claim takes over the atespace the hook Job
						// made, where the release refuses an existing atespace
						// without it (PlatformController.atespaces.adopt).
						if PlatformController.atespaces.adopt {
							adopt: true
						}
						deletionPolicy: "Orphan"
					}
				}
			}

			// The claim's own approval for its wildcard, this one name from the
			// private CA, in the shim's namespace, and no CA. Not an entry in
			// PrivateCA.requesters: that would reach the cluster on private-ca's
			// sync, which nothing orders against this one, and a request denied
			// first waits on cert-manager's back-off. Wave -1, and Argo CD's
			// health check for the kind holds the next wave until
			// approver-policy reports it Ready (components/argocd), so the policy
			// is in place before the Certificate is.
			//
			// One policy that applies and allows a request is enough, so
			// private-ca-substrate-shim, which does not list the name, and
			// deny-all do not stand in its way. The name is checked to be within
			// the root's subtrees, as an entry in PrivateCA.requesters is.
			CertificateRequestPolicy: "project-\(NAME)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				spec: {
					allowed: {
						dnsNames: (#Exactly & {names: [ShimAtespace.hostname & PrivateCA.#Within]}).out
						isCA: false
					}
					selector: {
						issuerRef: PrivateCA.issuerRef
						namespace: matchNames: [AG.namespace]
					}
				}
			}

			// cert-manager's controller may use that one policy, as it may the
			// platform's (components/private-ca). Without this the policy does
			// not apply to the request, and deny-all denies it.
			ClusterRole: "approver-policy:project-\(NAME)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				rules: [{
					apiGroups: ["policy.cert-manager.io"]
					resources: ["certificaterequestpolicies"]
					verbs: ["use"]
					resourceNames: ["project-\(NAME)"]
				}]
			}
			ClusterRoleBinding: "approver-policy:project-\(NAME)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     "approver-policy:project-\(NAME)"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      PrivateCA.certManager.name
					namespace: PrivateCA.certManager.namespace
				}]
			}

			// The atespace's wildcard, in the shim's namespace.
			Certificate: "\(ShimAtespace.name)-wildcard": {
				metadata: {
					namespace: AG.namespace
					labels:    Labels
				}
				spec: ShimAtespace.certificate & {dnsNames: [ShimAtespace.hostname]}
			}

			// The atespace's listener on the shim's Gateway, which allows
			// ListenerSets from its own namespace.
			ListenerSet: "project-\(NAME)": {
				metadata: {
					namespace: AG.namespace
					labels:    Labels
				}
				spec: {
					parentRef: {
						group: "gateway.networking.k8s.io"
						kind:  "Gateway"
						name:  AG.name
					}
					listeners: [ShimAtespace.listener]
				}
			}

			// The route to the router on that listener, in the router's
			// namespace, as the platform's atespaces' are, so it needs no
			// ReferenceGrant.
			HTTPRoute: "\(AG.name)-\(NAME)": {
				metadata: {
					namespace: S.namespace
					labels:    Labels
				}
				spec: {
					parentRefs: [{
						group:       "gateway.networking.k8s.io"
						kind:        "ListenerSet"
						namespace:   AG.namespace
						name:        "project-\(NAME)"
						sectionName: ShimAtespace.listener.name
					}]
					rules: [{backendRefs: [{name: S.router.name, port: S.router.port}]}]
				}
			}

			// The atespace's rule, on the shim's Gateway. A policy of its own
			// rather than a rule in the Gateway's ate, so that the claim stays
			// in this Application: ALLOW policies on a Gateway add up, and no
			// other claim's rule, or the platform's, reads this one.
			AuthorizationPolicy: "project-\(NAME)": {
				metadata: {
					namespace: AG.namespace
					labels:    Labels
				}
				spec: {
					targetRefs: [{
						group: "gateway.networking.k8s.io"
						kind:  "Gateway"
						name:  AG.name
					}]
					action: "ALLOW"
					// A claim whose atespace holos-api edits admits none of
					// holos-api's actors (HolosAPI.shim): a static site is
					// reached through the gate alone. Nor any of
					// capabilities-controller's (Capabilities.shim).
					let R = ShimAtespace.rule
					rules: [
						if len(GuardedActors) == 0 {R},
						if len(GuardedActors) > 0 {
							from: R.from
							to: [{operation: {
								hosts:    R.to[0].operation.hosts
								notHosts: GuardedActors
							}}]
							when: R.when
						},
					]
				}
			}
		}

		// The claim's zone on the ingress Gateway, *.<claim>.<domain>
		// (IngressGateway.claimed), which every claim has, with a route or
		// without. The pattern is the atespace's on the shim, above, in
		// istio-ingress.
		{
			// The claim's own approval for the zone's wildcard, this one
			// name from the private CA, in the ingress Gateway's namespace,
			// and no CA, at wave -1, for the reasons the atespace's has
			// (above). private-ca-istio-ingress does not list the name and
			// need not. Its name, and the zone's other objects', is not the
			// atespace's (IngressGateway.#Claim.resource).
			CertificateRequestPolicy: (Zone.resource): {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				spec: {
					allowed: {
						dnsNames: (#Exactly & {names: [Zone.hostname & PrivateCA.#Within]}).out
						isCA: false
					}
					selector: {
						issuerRef: PrivateCA.issuerRef
						namespace: matchNames: [IG.namespace]
					}
				}
			}

			// cert-manager's controller may use that one policy.
			ClusterRole: "approver-policy:\(Zone.resource)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				rules: [{
					apiGroups: ["policy.cert-manager.io"]
					resources: ["certificaterequestpolicies"]
					verbs: ["use"]
					resourceNames: [Zone.resource]
				}]
			}
			ClusterRoleBinding: "approver-policy:\(Zone.resource)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     "approver-policy:\(Zone.resource)"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      PrivateCA.certManager.name
					namespace: PrivateCA.certManager.namespace
				}]
			}

			// The zone's wildcard, in the ingress Gateway's namespace, where
			// the listener reads its Secret.
			Certificate: (Zone.resource): {
				metadata: {
					namespace: IG.namespace
					labels:    Labels
				}
				spec: Zone.certificate & {dnsNames: [Zone.hostname]}
			}

			// The zone's listener on the ingress Gateway, which allows
			// ListenerSets from its own namespace on a cluster with a claim
			// (IngressGateway.listenerSets). Its routes are the claim's own,
			// in the claim's namespace (Zone.parentRef).
			ListenerSet: (Zone.resource): {
				metadata: {
					namespace: IG.namespace
					labels:    Labels
				}
				spec: {
					parentRef: {
						group: "gateway.networking.k8s.io"
						kind:  "Gateway"
						name:  IG.name
					}
					listeners: [Zone.listener]
				}
			}
		}

		// The claim's parts of the zones that a service of the platform answers
		// (IngressGateway.#ProjectZone):
		//
		//   - *.<claim>.sites.<domain>, the static sites, where the cluster has
		//     them, whether or not the claim opts in to anything (Static_Sites
		//     interview Q6);
		//   - *.<claim>.workloads.<domain>, the URLs of the workloads, on a claim
		//     that may make them (Capabilities.urls).
		//
		// The same five objects as the claim's own zone, above, for the same
		// reasons, and the route, in the service's namespace, to its gate.
		for Part in [
			if HolosAPI.staticSites.projects[NAME] != _|_ {HolosAPI.staticSites.#Project & {name: NAME}},
			if WorkloadsEdit {Capabilities.urls.#Project & {name: NAME}},
		] {
			CertificateRequestPolicy: (Part.resource): {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				spec: {
					allowed: {
						dnsNames: (#Exactly & {names: [Part.hostname & PrivateCA.#Within]}).out
						isCA: false
					}
					selector: {
						issuerRef: PrivateCA.issuerRef
						namespace: matchNames: [IG.namespace]
					}
				}
			}
			ClusterRole: "approver-policy:\(Part.resource)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				rules: [{
					apiGroups: ["policy.cert-manager.io"]
					resources: ["certificaterequestpolicies"]
					verbs: ["use"]
					resourceNames: [Part.resource]
				}]
			}
			ClusterRoleBinding: "approver-policy:\(Part.resource)": {
				metadata: {
					labels: Labels
					annotations: "argocd.argoproj.io/sync-wave": "-1"
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     "approver-policy:\(Part.resource)"
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      PrivateCA.certManager.name
					namespace: PrivateCA.certManager.namespace
				}]
			}
			Certificate: (Part.resource): {
				metadata: {
					namespace: IG.namespace
					labels:    Labels
				}
				spec: Part.certificate & {dnsNames: [Part.hostname]}
			}
			ListenerSet: (Part.resource): {
				metadata: {
					namespace: IG.namespace
					labels:    Labels
				}
				spec: {
					parentRef: {
						group: "gateway.networking.k8s.io"
						kind:  "Gateway"
						name:  IG.name
					}
					listeners: [Part.listener]
				}
			}
			HTTPRoute: (Part.route.name): {
				metadata: {
					namespace: Part.namespace
					labels:    Labels & Part.route.labels
				}
				spec: {
					parentRefs: [Part.parentRef]
					hostnames: [Part.hostname]
					rules: [{backendRefs: [{name: Part.service, port: 80}]}]
				}
			}
		}

		// The claim's route (#Project.route), where it declares one: the
		// hostname <host>.<claim>.<domain>, on the claim's zone, to a sign-in
		// proxy of the claim's own, in front of the claim's Service
		// (ClaimRoute). The platform's, in this Application: the route
		// decides what is in front of the workload, and the claim's
		// manifests may hold no route, policy or Keycloak kind
		// (#ProjectKinds). The owner, admin in the namespace, could still
		// delete the proxy or the policies with kubectl, so sign-in keeps out
		// everyone who is not the claim's owner, and not the owner
		// (README.md, A claim's route).
		if P.route != _|_ {
			let R = ClaimRoute.#For & {project: NAME, route: P.route}

			// Every path goes to the proxy, and none to the workload, which
			// would bypass sign-in. The gateway removes a client's identity
			// headers first, which the proxy sets for the workload once a
			// person has signed in (OAuth2Proxy.identityHeaders).
			//
			// The sign-out path, which ends the person's whole Keycloak
			// session (#ClaimRouteProxyArgs), reaches the proxy only from the
			// route's own pages or from a URL the person typed: a request
			// whose Sec-Fetch-Site is same-origin or none (ClaimRoute.signOut).
			// Any other, such as an image or a link on another claim's app,
			// which is the same site under the cluster's domain, is redirected
			// to / and never reaches the proxy, so no page can sign a visitor
			// out of the realm. The Gateway API ranks a rule with a header
			// match above one with the same exact path and none, and both
			// above the catch-all, as Istio orders them (sortHTTPRoutes).
			let ToProxy = {
				filters: [{
					type: "RequestHeaderModifier"
					requestHeaderModifier: remove: OAuth2Proxy.identityHeaders
				}]
				backendRefs: [{name: RP.name, port: RP.port}]
			}
			HTTPRoute: (RP.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					parentRefs: [R.parentRef]
					hostnames: [R.hostname]
					rules: [
						ToProxy & {
							matches: [{
								path: {type: "Exact", value: ClaimRoute.signOut.path}
								headers: [{
									type:  "RegularExpression"
									name:  "Sec-Fetch-Site"
									value: ClaimRoute.signOut.fetchSite
								}]
							}]
						},
						{
							matches: [{path: {type: "Exact", value: ClaimRoute.signOut.path}}]
							filters: [{
								type: "RequestRedirect"
								requestRedirect: {
									path: {type: "ReplaceFullPath", replaceFullPath: "/"}
									statusCode: 302
								}
							}]
						},
						ToProxy,
					]
				}
			}

			// The proxy's client: public, so no secret sits in the namespace
			// its owner administers, and standard flow to the proxy's one
			// callback, with PKCE. It gets the
			// realm's default scopes, groups among them. It names the
			// Instance in keycloak, which the claim's ReferenceGrant, above,
			// allows for Client.
			Client: (R.client): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					clientId:    R.client
					type:        "public"
					description: "The route of the project \(NAME)"
					instanceRef: PlatformController.instance
					redirectUris: [R.callback]
				}
			}

			// The proxy's own identity, the one mesh identity the workload's
			// policy admits (below). A claim's own manifests may not run as
			// it, nor carry the proxy's labels (#ManifestImpersonation,
			// manifests.cue). It calls no Kubernetes API, so it mounts no
			// token.
			ServiceAccount: (RP.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				automountServiceAccountToken: false
			}

			// The sign-in proxy, one replica, as a board's: the image kagent's
			// runs (OAuth2Proxy), the chart's user, probes and security
			// context. The cookie secret comes from the generated Secret
			// (below) and the private root from trust-manager's ConfigMap,
			// which every namespace has: Keycloak is reached at its public
			// name through the ingress Gateway, whose certificate the private
			// CA issues. The kubelet's probes reach an ambient pod from
			// 169.254.7.127, which ztunnel's policy does not see.
			Deployment: (RP.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					replicas: 1
					selector: matchLabels: RP.pods
					template: {
						metadata: labels: RP.pods & Labels
						spec: {
							serviceAccountName:           RP.name
							automountServiceAccountToken: false
							securityContext: {
								runAsNonRoot: true
								runAsUser:    2000
								runAsGroup:   2000
								seccompProfile: type: "RuntimeDefault"
							}
							containers: [{
								name:  "oauth2-proxy"
								image: OAuth2Proxy.image
								args: (#ClaimRouteProxyArgs & {"R": R}).out
								env: [
									{
										name: "OAUTH2_PROXY_COOKIE_SECRET"
										valueFrom: secretKeyRef: {name: RP.cookie, key: "cookie-secret"}
									},
									{name: "SSL_CERT_FILE", value: "\(OAuth2Proxy.caMount)/\(PrivateCA.bundleKey)"},
								]
								ports: [{name: "http", containerPort: RP.port, protocol: "TCP"}]
								livenessProbe: httpGet: {path: "/ping", port: "http"}
								readinessProbe: httpGet: {path: "/ready", port: "http"}
								volumeMounts: [{name: "private-ca", mountPath: OAuth2Proxy.caMount, readOnly: true}]
								resources: {
									requests: {cpu: "10m", memory: "32Mi"}
									limits: memory: "128Mi"
								}
								securityContext: {
									allowPrivilegeEscalation: false
									readOnlyRootFilesystem:   true
									capabilities: drop: ["ALL"]
								}
							}]
							volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
						}
					}
				}
			}

			// The route's backend, the proxy on its port.
			Service: (RP.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					selector: RP.pods
					ports: [{
						name:       "http"
						port:       RP.port
						targetPort: RP.port
						protocol:   "TCP"
					}]
				}
			}

			// The namespace is in ambient, so the ingress Gateway reaches the
			// proxy over HBONE, where a NetworkPolicy would see 15008 and not
			// the proxy's port. ztunnel admits the gateway's mesh identity on
			// that port alone, as it does for a board's login.
			AuthorizationPolicy: (RP.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					selector: matchLabels: RP.pods
					action: "ALLOW"
					rules: [{
						from: [{source: principals: [IngressGateway.principal]}]
						to: [{operation: ports: ["\(RP.port)"]}]
					}]
				}
			}

			// The workload takes requests from the proxy's mesh identity
			// alone, by its ServiceAccount, not by a label an owner's pod
			// could carry: ztunnel refuses every other caller to the pods
			// the claim's Service selects, on any port, a plaintext caller
			// with no identity among them, so a pod in another claim's
			// namespace that dials the Service, or a pod's address, does not
			// get past sign-in. A DENY, so an ALLOW policy beside it cannot
			// open it again. The
			// kubelet's probes are not seen, as above.
			AuthorizationPolicy: (ClaimRoute.upstreamPolicy): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					selector: matchLabels: manifests["Service/\(P.route.service)"].object.spec.selector
					action: "DENY"
					rules: [{from: [{source: notPrincipals: [R.principal]}]}]
				}
			}

			// The cookie secret, 32 letters and digits, which oauth2-proxy
			// decodes as base64url to 24 bytes, an AES-192 key, generated in
			// the claim's namespace, as a board's is. The owner, admin there,
			// can read it, and so could decrypt the session cookie of another
			// of the claim's people, which holds their tokens for the claim's
			// client: good for this route and nothing else, whose workload
			// the owner already runs. Accepted.
			(#GeneratedSecret & {
				name:      RP.cookie
				namespace: NAME
				generator: spec: secretKeys: ["cookie-secret"]
			}).resources
		}

		// Temporal, where the claim opts in (#Project.temporal), on a cluster
		// that takes temporal, which claimTemporal, folded into NAME, has
		// already checked (README.md, A claim opts in to Temporal). The
		// temporal component makes the Temporal namespace, named for the
		// claim (Temporal.claims); this is everything else, in the claim's
		// namespace, where its owners can read it all, the client's secret
		// and the token included, which reach the claim's own namespace and
		// nothing more.
		if P.temporal {
			let T = Temporal.#Claim & {name: NAME}

			// The roles: one value of the temporal-permissions attribute on
			// each role group, which the temporal and temporal-ui clients
			// aggregate into the permissions claim of the member's access
			// token. Every role group exists whether or not the claim names
			// an editor or a viewer, so each has its value.
			for ROLE, G in Groups {
				GroupAttribute: "\(NAME)-temporal-\(ROLE)": {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						groupRef: name: G.resource
						instanceRef: PlatformController.instance
						key:         Temporal.authorization.attribute
						value:       T.roles[ROLE]
					}
				}
			}

			// The machine identity and its token (#WorkerIdentity), in the
			// claim's namespace.
			(#WorkerIdentity & {
				claim:       T
				namespace:   NAME
				labels:      Labels
				description: "The Temporal workers of the project \(NAME)"
			}).resources

			// The worker controller's Connection, on a cluster that takes
			// it: the frontend's public address, the token Secret's token as
			// the API key, and its ca.crt as the CA to trust beside the
			// system's. The controller reads the token from the Secret again
			// for every call (sdkclient.NewAPIKeyDynamicCredentials), and the
			// CA when it first dials. It hands a worker pod the address, the
			// namespace, TEMPORAL_TLS, the CA's path and the token as
			// TEMPORAL_API_KEY (internal/k8s at v1.15.0). That variable is
			// read once, when the pod starts, and its token expires 15
			// minutes later: a worker that runs longer reads the token again
			// from /etc/temporal/tls-ca/token, where the controller mounts
			// this Secret and the kubelet keeps it current. The claim's people
			// may read it but not write it: no role that writes the kind
			// aggregates into admin or edit (components/temporal-worker-controller).
			if Takes["temporal-worker-controller"] {
				Connection: (T.connection): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						hostPort: T.address
						apiKeySecretRef: {
							name: T.token.secret
							key:  T.token.key
						}
						tls: caCertSecretRef: name: T.token.secret
					}
				}
			}

			// Where the server is, for the claim's workers and its people:
			// the Temporal namespace, the frontend's public gRPC address,
			// which a worker dials with TLS through the ingress gateway, the
			// UI's page of the namespace's workflows, the name the worker
			// controller's Connection here will take, the Secret and key
			// that hold the token, and the ConfigMap and key that hold the
			// private root the address is served under: trust-manager's,
			// which every namespace has. The root is the cluster's own,
			// made in the cluster, so it is named here, not copied. Nothing
			// in it is secret.
			ConfigMap: (T.configMap): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				data: {
					namespace:   T.namespace
					address:     T.address
					ui:          T.ui
					connection:  T.connection
					audience:    T.audience
					tokenSecret: T.token.secret
					tokenKey:    T.token.key
					caConfigMap: PrivateCA.bundle
					caKey:       PrivateCA.bundleKey
				}
			}
		}

		// The project's AppProject. Its Application may sync only from
		// the cluster's repository, at commits signed as the platform's
		// are where the cluster has keys (Cluster.source), into
		// the project's namespace alone, and no cluster-scoped kind, since
		// it has no clusterResourceWhitelist. Within the namespace it may
		// sync the kinds of AllowedKinds and nothing else: workloads, Services,
		// ConfigMaps, ServiceAccounts, volume claims, autoscalers and
		// NetworkPolicies (#ProjectKinds, manifests.cue), ReplicaSets and Pods so
		// that Argo CD shows a workload's pods (#ProjectVisibleKinds).
		// A list, where this was
		// a blacklist, so a kind a later release of Kubernetes, Istio or a CRD
		// adds is refused until someone adds it there. #ProjectKinds says why
		// each kind is on it, and why the rest are not: among them Secret,
		// since a claim's manifests are public; Role and RoleBinding, since
		// the claim's RBAC is the platform's; holos-controller's kinds, since
		// the claim's ReferenceGrant lets this namespace's Keycloak resources
		// name the realm's Instance, so an adopting Group here could take over
		// any group in the realm; the Gateway API's and Istio's networking
		// kinds, since a route on the ingress Gateway's shared listener, which
		// admits routes from every namespace, could take a path on any
		// hostname,
		// and a ServiceEntry or VirtualService is exported to the whole mesh;
		// Istio's extensions and telemetry kinds, which act on the proxies,
		// Substrate's WorkerPool, whose
		// workers run privileged; and Argo CD's kinds. The claim's own
		// manifests are checked against #ProjectKinds at the render
		// (claimManifests), so this is what enforces a list in the cluster, for
		// whatever reaches the Application past the render.
		//
		// The AppProject has no roles: the claim's owners do not change the
		// claim's Application in Argo CD. On a cluster that promotes, the
		// check before the sync refuses Helm, Kustomize, plugins and Jsonnet
		// on every Application, a claim's too, and only a trusted digest
		// (components/kyverno, policy.cue).
		//
		// Wave ClaimWave, after every platform component the root syncs
		// (argocd-apps), and one before the Application that names it.
		AppProject: (NAME): {
			metadata: {
				namespace: ArgoCD.namespace
				labels:    Labels
				annotations: "argocd.argoproj.io/sync-wave": "\(ClaimWave)"
			}
			spec: {
				description: "The project \(NAME), synced from \(Source.repoURL)"
				sourceRepos: Source.claimSourceRepos
				destinations: [{
					server:    "https://kubernetes.default.svc"
					namespace: NAME
				}]
				namespaceResourceWhitelist: [for KIND, K in AllowedKinds {group: K.group, kind: KIND}]
				if len(Source.signingKeys) > 0 {
					signatureKeys: [for K in Source.signingKeys {keyID: K.id}]
				}
			}
		}

		// The project's Application, in its AppProject, syncing its own
		// directory (Directory, which the project- tasks below write) from the
		// cluster's source into its namespace, as the platform's Applications do
		// (components/argocd-apps): automated, with prune and selfHeal,
		// server-side, and retried. No resources-finalizer, as theirs have
		// none, so deleting it leaves what it synced.
		//
		// Wave ClaimWave+1. On a promoting cluster the root syncs the
		// claims' AppProjects and Applications from the apps artifact
		// (cmd/render), so the claims come after every platform
		// component and a claim the root waits on cannot hold one back.
		// The root does not wait on them either: the health check of an
		// Application (components/argocd) reports a claim's Healthy to its
		// parent. On a git cluster, project-<claim> syncs them, and the
		// waves only order them after the claim's other objects.
		Application: (NAME): {
			metadata: {
				namespace: ArgoCD.namespace
				labels:    Labels
				annotations: "argocd.argoproj.io/sync-wave": "\(ClaimWave+1)"
			}
			spec: {
				project: NAME
				destination: {
					server:    "https://kubernetes.default.svc"
					namespace: NAME
				}
				source: {
					repoURL:        Source.repoURL
					targetRevision: Source.targetRevision
					path: (Source.#Path & {deploy: Directory}).path
				}
				syncPolicy: {
					if Cluster.autoSync {
						automated: {
							prune:    true
							selfHeal: true
						}
					}
					syncOptions: ["ServerSideApply=true"]
					retry: {
						limit: 10
						backoff: {
							duration:    "5s"
							factor:      2
							maxDuration: "3m"
						}
					}
				}
			}
		}
	}

	// own is the claim's own directory (Directory), which its Application
	// syncs.
	// The project's own directory, which its Application syncs. It holds
	// the one ConfigMap project, describing the claim, so the Application has
	// something to be Synced and Healthy with, and the claim's own
	// manifests, from projects/<claim>/ (OwnManifests, below).
	//
	// On a cluster whose registry is plain it names the registry the claim's
	// images are under. The owners are admin in the namespace, so they can read
	// it; nothing in it is secret.
	own: #Resources & OwnManifests & {
		ConfigMap: project: {
			metadata: {
				namespace: NAME
				labels:    Labels
			}
			data: {
				name: NAME
				owners: strings.Join([for O in members.owner {O.email}], "\n")
				ownerAccess: P.ownerAccess
				ownerGroup:  Groups.owner.claim
				if len(members.editor) > 0 {
					editors: strings.Join([for O in members.editor {O.email}], "\n")
				}
				if len(members.viewer) > 0 {
					viewers: strings.Join([for O in members.viewer {O.email}], "\n")
				}

				// On a cluster whose registry is plain, the registry the
				// claim's images are under, as <registry>/<claim>/<image>,
				// pulled with no credential (PlainRegistry,
				// components/plain-registry.cue).
				if PlainRegistry.enabled {
					registry: PlainRegistry.host
				}
			}
		}
	}

	// tasks are the project component's: the claim's objects in the
	// platform's Application, project-<claim>, and, under the prefix
	// project-, its own directory.
	tasks: (#ResourcesTasks & {resources: platform}).tasks
	tasks: (#ResourcesTasks & {
		prefix:    "project-"
		generated: "project-resources.yaml"
		directory: Directory
		resources: own
	}).tasks
}
