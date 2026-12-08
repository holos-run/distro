package holos

import (
	"encoding/json"
	"list"
	"strings"

	proj "go.holos.run/distro/holos/projects"
)

// #ClaimRender renders every object of one claim from three things: its name
// and its claim (#Project), its members as the people resolve them, and the
// cluster's data (Cluster, and the platform's definitions in components/). The
// project component (components/project) gives it a claim of the collection,
// projects.<claim>, and its outputs are that component's two artifacts. A test
// (holos/rendertest, TestClaimPlaceholder) gives it the placeholder claim
// (#ClaimPlaceholderRender, below), which no cluster renders, so that the
// next step of the Claim_Records_On_KRO planning project can render a
// ResourceGraphDefinition from the same definitions and replace the
// placeholder's name and owner with KRO expressions.
//
// Every string of the claim's objects that holds its name or an owner is built
// here from name and members alone, so the placeholder's appears wherever a
// real claim's would. What a claim's render reads from beyond the claim, its
// members and the cluster is passed in as an input, and listed:
//
//   - members: each member's username, email and account, resolved against
//     the realm's people and the people collection, and whether they are one
//     of the site's owners (platform) or in the collection by their own
//     selector (person), which decides whether the claim renders their User;
//   - bindings: the claim's bindings on the cluster (clusterBindings,
//     collections.cue), which give its AppProject the owner role and the
//     kinds the products' project buckets render;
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
//
// app.cue, beside this file, renders the App kind's ResourceGraphDefinition
// from this definition (the next step). What it reckons with:
//
//   - It renders from components/project/, as a component instance of this
//     directory or a file beside this one, until holos's CUE is past that
//     bug.
//   - KRO reads ${...} in a child's strings as an expression. The atespace
//     Job's scripts (SetupScript, MachinesScript) hold
//     'authorization: Bearer ${ATE_TOKEN}' for grpcurl's -expand-headers. On
//     marina, PlatformController.atespaces.only is set and the Job is not
//     rendered, but on a cluster where it is, the string collides with KRO's
//     syntax and needs escaping or the Atespace alone.
//   - The name's checks do not survive the placeholder's replacement: the
//     #Name pattern and its 54 characters, Projects.#Unreserved's reserved
//     names (the platform's, every username on the cluster), and the
//     collection's checks the project component folds into the name. They
//     move into the App CRD's validation or an admission check.
#ClaimRender: {
	// name is the claim's name, already checked, and claim the claim.
	name:  string
	claim: _
	// members are the claim's members by role (#ProjectRoles) and then email,
	// each with username, email, platform, person and account (Members,
	// components/project).
	members: {[string]: [string]: _}
	// bindings are the claim's bindings on this cluster, and manifests its own
	// manifests by key, as above.
	bindings: [...]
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

	// Groups are the Keycloak groups of the roles (#ProjectRoleGroupPath),
	// each with its Group resource's name, the path after projects/ with
	// dashes.
	let Groups = {
		for ROLE in #ProjectRoles {
			(ROLE): (#ProjectRoleGroupPath & {project: NAME, role: ROLE}) & {
				resource: "\(NAME)-roles-\(ROLE)"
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

	// Bound is whether the claim has a binding on this cluster (clusterBindings,
	// collections.cue), and KeycloakKinds the kinds of keycloak.holos.run the
	// claim's namespace may make in the realm (the ReferenceGrant, below): the
	// claim's own Group, User and GroupMembership, and Client, which its route's
	// sign-in makes (Route, below), as a bound product does for its login, as
	// Planboard's does (components/product-planboard). On every claim, route or
	// none, so a claim that adds one changes nothing in the realm's namespace.
	let Bound = len(bindings) > 0

	// AllowedKinds are what the claim's AppProject allows, by kind with its
	// group (AppProject, below): the kinds of the claim's own manifests,
	// #ProjectKinds; ReplicaSet and Pod, #ProjectVisibleKinds, so that Argo CD
	// shows a workload's pods; and the kinds the project bucket of each product
	// bound to the claim on this cluster renders, its projectKinds (products/),
	// such as Planboard's AuthorizationPolicy and RequestAuthentication, and only
	// where it is bound.
	let AllowedKinds = {
		for K, V in #ProjectKinds {(K): V}
		for K, V in #ProjectVisibleKinds {(K): V}
		for B in bindings
		for R in B.productRefs
		for K, V in products[R.name].projectKinds {(K): V}
	}
	// GroupAttribute is among them on every claim, opted in to Temporal or
	// not: a claim's Temporal roles name the Instance too (Temporal, below),
	// and a claim that opts out still needs the grant while the controller's
	// finalizer removes its values from the realm, in the same sync that
	// removes the GroupAttributes. Owners cannot make one: the admin
	// ClusterRole has no write verb on holos-controller's kinds and the
	// claim's AppProject refuses them.
	let KeycloakKinds = ["Group", "User", "GroupMembership", "Client", "GroupAttribute"]

	// OwnerPolicies are what the owner role on a bound claim's AppProject may do
	// to the claim's Applications (AppProject, below), each on <claim>/*: see them,
	// sync them, change them, which is how an owner turns self-heal off and on
	// (project-<claim> leaves the Application's spec.syncPolicy.automated to the
	// owner, components/argocd-apps, OwnerSyncPolicy, and puts back with its
	// server-side self-heal every other field this render sets; a field the owner
	// adds and the render does not set, such as spec.sources or
	// metadata.finalizers, stays, README.md, Owners in Argo CD), run their
	// resources' actions, such as a Deployment's restart, and read their pods'
	// logs. Not delete, create or override, and nothing on exec. update is
	// the Application alone: Argo CD 3 checks a change to a resource it manages as
	// update/<group>/<kind>/<namespace>/<name>, which nothing here grants, since
	// server.rbac.disableApplicationFineGrainedRBACInheritance is left at its
	// default, true. Argo CD adds get on the AppProject itself to every role.
	let OwnerPolicies = [
		{resource: "applications", action: "get"},
		{resource: "applications", action: "sync"},
		{resource: "applications", action: "update"},
		{resource: "applications", action: "action/*"},
		{resource: "logs", action: "get"},
	]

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
	//
	// On a cluster that runs machines-api the policy is the one exception
	// (MachinesScript, below): it is also changed when it disagrees with the claim
	// about the Machines API.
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

	// MachinesScript is SetupScript on a cluster that runs machines-api
	// (Takes["machines-api"]), where a claim opts in to the Machines API
	// (#Project.machinesAPI) or out of it after its atespace was made. The
	// atespace is made as before. The policy is read: one that does not exist is
	// created as rendered, and one that names the server's ServiceAccount
	// (MachinesAPI.principal) in any binding when the claim has not opted in, or
	// does not name it as editor when the claim has, is replaced with the rendered one (SetupPolicy), with the
	// uid and version the API returned, which an update must name, as
	// product-planboard's hook does for its egress policy. A policy that already
	// agrees with the claim is left alone, so what an owner added through the API
	// stays until the claim opts in or out, and an update that races another
	// change fails on the version and fails the Job. 69 is NotFound. The requests
	// are in the environment (MachinesEnv), and the API's JSON is read with sed, as
	// product-planboard's hook reads it, since the image has no jq.
	let MachinesScript = """
		set -eu
		ATE_TOKEN=$(cat \(SetupDir)/token)
		export ATE_TOKEN

		rpc() {
		  grpcurl -cacert \(SetupDir)/ca.pem -max-time 30 \\
		    -expand-headers -H 'authorization: Bearer ${ATE_TOKEN}' \\
		    -d "$2" \(S.api.host):\(S.api.port) \(S.api.service)/"$1"
		}

		uid() { printf '%s\\n' "$1" | sed -n 's/.*"uid": *"\\([^"]*\\)".*/\\1/p' | head -n 1; }
		version() { printf '%s\\n' "$1" | sed -n 's/.*"version": *"\\([0-9]*\\)".*/\\1/p' | head -n 1; }

		status=0
		rpc CreateAtespace "$CREATE_ATESPACE" >/dev/null || status=$?
		case "$status" in
		0) echo "CreateAtespace: created" ;;
		70) echo "CreateAtespace: already exists" ;;
		*) exit "$status" ;;
		esac

		status=0
		policy=$(rpc GetAtespaceAccessPolicy "$POLICY_REF") || status=$?
		case "$status" in
		0)
		  # Opted in: the server must be editor. Not opted in: it must be in no
		  # binding at all.
		  if [ "$OPTED_IN" = true ]; then
		    found=$(printf '%s\\n' "$policy" | sed -n '/"role": *"editor"/,/]/p')
		  else
		    found=$policy
		  fi
		  named=false
		  if printf '%s\\n' "$found" | grep -qF "\\"$SERVICE\\""; then named=true; fi
		  if [ "$named" = "$OPTED_IN" ]; then
		    echo "access policy: agrees with the claim (machinesAPI: $OPTED_IN)"
		  else
		    rpc UpdateAtespaceAccessPolicy "$(printf "$UPDATE_POLICY" "$(uid "$policy")" "$(version "$policy")")" >/dev/null
		    echo "access policy: updated (machinesAPI: $OPTED_IN)"
		  fi
		  ;;
		69)
		  rpc CreateAtespaceAccessPolicy "$CREATE_POLICY" >/dev/null
		  echo "access policy: created"
		  ;;
		*) exit "$status" ;;
		esac
		"""

	// OptedIn is whether the claim opts in to the Machines API. claimMachinesAPI,
	// folded into NAME, has already refused it on a cluster without Substrate, the
	// shim or machines-api.
	let OptedIn = P.machinesAPI
	let MA = MachinesAPI

	// Robot is whether the claim's Organization declares machines-api's push
	// robot (MachinesAPI.registryFront): an opted-in claim on a cluster whose
	// pins turn the registry front on. RobotSecret is its Secret's name in
	// machines-api's namespace, which the server reads.
	let Robot = OptedIn && MA.registryFront.enabled
	let RobotSecret = "\(MA.registryFront.secretPrefix)\(NAME)"

	// PushRobots are the push robots of the products the claim is bound to on
	// this cluster (#Product.pushRobot, products/): a robot of the claim's
	// Organization, whose Secret holos-controller writes into the claim's own
	// namespace, for the product's clients. An Organization has one robot, so
	// a second, or one beside machines-api's, fails the render with a sentence
	// (RobotConflict).
	let PushRobots = [for B in bindings for R in B.productRefs if products[R.name].pushRobot != _|_ {products[R.name].pushRobot}]
	let PushRobot = len(PushRobots) > 0
	let RobotConflict = [
		if len(PushRobots) > 1 {"claim \(NAME) is bound to more than one product with a push robot, and its Organization has one robot (#Product.pushRobot, products/products.cue)"},
		if PushRobot && Robot {"claim \(NAME) opts in to the Machines API, whose registry front has the Organization's one robot, and is bound to a product with a push robot (#Product.pushRobot, products/products.cue)"},
	]

	// SetupPolicy is the CreateAtespaceAccessPolicy request: a policy's name is
	// always default, and its members are principals as kubectl ate's manifests
	// write them, with the user: prefix. ProjectClient owns the atespace, and on a
	// claim that opts in to the Machines API the server's ServiceAccount is editor,
	// which covers templates, actors and egress policies, and is no owner of this
	// atespace or of any other (interview Q6).
	let SetupPolicy = {
		atespace: name: NAME
		accessPolicy: {
			metadata: name: "default"
			bindings: [{
				role: "owner"
				members: ["user:\(ProjectClient)"]
			}, if OptedIn {
				role: "editor"
				members: [MA.principal]
			}]
		}
	}

	// MachinesEnv is MachinesScript's. UPDATE_POLICY is a printf format, for the
	// uid and version only the API knows.
	let MachinesEnv = [
		{name: "SERVICE", value: MA.principal},
		{name: "OPTED_IN", value: "\(OptedIn)"},
		{name: "CREATE_ATESPACE", value: json.Marshal({atespace: metadata: name: NAME})},
		{name: "POLICY_REF", value: json.Marshal({atespace: name: NAME, name: "default"})},
		{name: "CREATE_POLICY", value: json.Marshal(SetupPolicy)},
		{name: "UPDATE_POLICY", value: json.Marshal(SetupPolicy & {accessPolicy: metadata: {uid: "%s", version: "%s"}})},
	]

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
	// as the ServiceAccount ate-client, or machines-api's app account, or whose
	// pods carry the labels one of their selectors selects
	// (#ManifestImpersonation, manifests.cue). Each fails the render with the
	// sentence as the object's name, as above. A bound product's component checks
	// its own objects the same way (components/product.cue). The route's policy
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
		let OWNERS = strings.Join([for E, _ in Cluster.site.owners {E}], ", ")
		name:              "platform-quota-ask-site-owners"
		figures:           Figures
		containerDefaults: C.containerDefaults
		if len(P.quota) == 0 {
			description: "The platform's default quota for claim \(NAME) on cluster \(Cluster.name) (claimQuota.default, clusters.cue)."
		}
		if len(P.quota) > 0 {
			description: "The quota claim \(NAME) asks for on cluster \(Cluster.name) (quota, projects/\(NAME).cue), with the platform's default for each figure it leaves out (claimQuota.default, clusters.cue)."
		}
		ask: "A claim's owner may ask for other figures with quota in projects/\(NAME).cue, up to \(strings.Join([for K, V in C.max {"\(K) \(V)"}], ", ")) on cluster \(Cluster.name) (claimQuota.max, clusters.cue); for more, ask the owners of site \(Cluster.site.name): \(OWNERS)."
	}

	// Directory is the project's own directory in deploy/ (#ProjectDirectory),
	// which its Application syncs: the second artifact. It holds only what this
	// component and the products bound to the claim render: a file put there by
	// hand is in no render's manifest (deploy/holos.manifest.json), so render.sh
	// and CI fail the pull request that committed it.
	let Directory = (#ProjectDirectory & {project: NAME}).path

	// PlatformResources are everything the claim renders into the platform's
	// Application, project-<claim>: the first artifact.
	PlatformResources=platform: #Resources & {
		// The namespace, named for the project, which is its one namespace.
		// In the mesh, as hello's is: the project's workloads talk to each
		// other and to the gateway over ztunnel's mutual TLS.
		Namespace: (NAME): metadata: {
			labels: Istio.ambient & Labels
			annotations: "argocd.argoproj.io/sync-wave": "-3"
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
				}
			}
			spec: hard: {
				for K, V in Quota.figures {
					(K): (#QuotaQuantity & {figure: K, in: V}).canonical
				}
			}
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
		// groups are bound in the namespace (#ProjectBoundRoles), the viewer
		// group to nothing in Kubernetes; each syncs a Quay team. Their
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

		// The Keycloak resources above, and a bound product's Client,
		// name the Instance in keycloak, another namespace, which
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
					// machines-api's push credential for the app
					// (MachinesAPI.registryFront), where the claim opts in
					// and the cluster's pins turn the front on: a robot of
					// this organization with write on its repositories,
					// whose Secret holos-controller writes into
					// machines-api's namespace under RobotGrant, below.
					// The push robot of the product the claim is bound to
					// (PushRobots), whose Secret holos-controller writes into
					// the claim's own namespace under PushRobotGrant, below.
					if PushRobot && !Robot {
						robot: {
							name: PushRobots[0].name
							role: "write"
							secretRef: {
								namespace: NAME
								name:      PushRobots[0].secret
							}
						}
					}
					if len(RobotConflict) > 0 {
						robot: RobotConflict[0] & {}
					}
					if Robot {
						robot: {
							name: MA.registryFront.robot
							role: MA.registryFront.role
							secretRef: {
								namespace: MA.namespace
								name:      RobotSecret
							}
						}
					}
				}
			}

			// The grant that lets this claim's Organization, and no other,
			// write its robot's Secret into machines-api's namespace, by
			// that one name: holos-controller writes a robot Secret only
			// where a grant there names it, from Organization in the
			// claim's namespace, and here the grant authorizes a write, not
			// a read. One for each claim, since a grant with two claims in
			// from would let either write the other's Secret. With the
			// claim, so removing the claim withdraws it and the controller
			// deletes the Secret and regenerates the token. Wave -1, so it
			// is there before the Organization asks for it.
			// The grant that lets the claim's Organization write its push
			// robot's Secret into the claim's own namespace, by that one name:
			// holos-controller asks for one even there. Wave -1, as above.
			if PushRobot && !Robot {
				ReferenceGrant: (PushRobots[0].secret): {
					apiVersion: "security.holos.run/v1alpha1"
					metadata: {
						namespace: NAME
						labels:    Labels
						annotations: "argocd.argoproj.io/sync-wave": "-1"
					}
					spec: {
						from: [{
							group:     "quay.holos.run"
							kind:      "Organization"
							namespace: NAME
						}]
						to: [{
							group: ""
							kind:  "Secret"
							name:  PushRobots[0].secret
						}]
					}
				}
			}
			if Robot {
				ReferenceGrant: (RobotSecret): {
					apiVersion: "security.holos.run/v1alpha1"
					metadata: {
						namespace: MA.namespace
						labels:    Labels
						annotations: "argocd.argoproj.io/sync-wave": "-1"
					}
					spec: {
						from: [{
							group:     "quay.holos.run"
							kind:      "Organization"
							namespace: NAME
						}]
						to: [{
							group: ""
							kind:  "Secret"
							name:  RobotSecret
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
		// to (ShimAtespace), and, on a claim that opts in to the Machines API,
		// machines-api-app, so editors deploy its app. The editor group
		// is bound whether or not the claim names an editor, as its Group
		// is made either way. The viewer group is bound to nothing.
		//
		// The subject is the group's full path with its leading slash,
		// /projects/<project>/roles/<role>, and the slash is the point. The
		// realm writes full paths into the groups claim, holos-authenticator
		// forwards each as an Impersonate-Group header with no prefix, and
		// the API server compares the header with this subject character
		// for character. A subject of the bare path, without the slash,
		// matches nothing: the member has no access, and nothing reports
		// it. So the subject is the group's claim (#ProjectRoleGroupPath),
		// the definition the authenticator's allowlist is made from
		// (#ProjectBoundGroupClaims),
		// and `grep -r /projects/<project>/roles/owner deploy/` finds both.
		let Access = #ProjectRoleAccess & {ownerAccess: P.ownerAccess}
		for ROLE in #ProjectBoundRoles {
			RoleBinding: "\(NAME)-\(ROLE)s": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     Access[ROLE]
				}
				subjects: [{
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Group"
					name:     Groups[ROLE].claim
				}]
			}
		}

		// The owners' and the editors' kubectl sign-in as objects of the
		// claim's own, where the authenticator's pin gate is on
		// (PlatformAuthenticator.groupGrants), in place of an entry in the two
		// shared lists, the Backend's groupMapping.anyOf and the
		// impersonator's resourceNames, which an object a claim renders cannot
		// append to. Only the bound roles (#ProjectBoundRoles): nothing in the
		// cluster binds the viewer group.
		//
		// The GroupGrant adds the owner and editor groups' claims to the
		// Backend's allowlist, in the authenticator's namespace, which the
		// manager watches alone and a claim's owner cannot write. It is the
		// same definition the RoleBindings above bind (#ProjectRoleGroupPath).
		//
		// The ClusterRole lets the impersonator impersonate those groups and
		// the owners and editors, oidc:<username>
		// (PlatformAuthenticator.usernamePrefix and usernameClaim,
		// preferred_username), by name, and nothing else; the
		// ClusterRoleBinding gives it to the impersonator. Neither list is
		// ever empty: the groups are always two names, and a claim with no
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
			let BoundGroups = list.SortStrings([for ROLE in #ProjectBoundRoles {Groups[ROLE].claim}])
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
							for USERNAME, _ in {for ROLE in #ProjectBoundRoles for O in members[ROLE] {(O.username): true}} {
								"\(HA.usernamePrefix)\(USERNAME)"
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

		// The app's objects of its own in machines-api's namespace, on a claim
		// that opts in to the Machines API, where its pin gate is on
		// (MachinesAPI.claimObjects), in place of an entry in a shared object
		// there, which a claim's object cannot append to (MachinesAPIClaims,
		// components/machines-api-claims.cue):
		//
		//   - the label on the Namespace, by which the server finds its apps
		//     (claimObjects.appLabel); an owner's admin cannot edit the
		//     Namespace, and the claim's own AppProject has no cluster kinds;
		//   - with appRoles, the app's sign-in, moved here from the machines-api
		//     component unchanged in name and content, and the waypoint's check
		//     of the app's host, an AuthorizationPolicy and a
		//     RequestAuthentication app-<claim>;
		//   - with registryFront, the server's get on the claim's robot Secret,
		//     a Role and RoleBinding machines-api-robots-<claim>.
		//
		// The objects this step adds carry the claim's Labels. The sign-in keeps
		// the machines-api component's names and content, so its move changes
		// only the Application its tracking-id names; that component put a
		// Prune=false guard on them beforehand, so the move cannot delete them
		// (PruneGuard, components/machines-api). The shared Role, the shared
		// policy's rules and the shared audiences keep this claim's entries,
		// so turning the gate on refuses nothing, until the pin
		// machinesAPI.claimObjectsOnly takes them out in a change of its own
		// (MachinesAPI.claimObjects.only,
		// the-shared-entries-and-the-hook-job-removed).
		if OptedIn && MA.claimObjects.enabled {
			let MC = #MachinesAPIClaim & {app: NAME}
			Namespace: (NAME): metadata: labels: (MA.claimObjects.appLabel): "true"
			if MA.appRoles.enabled {
				MC.signin
				for KIND, OBJS in MC.policy for N, OBJ in OBJS {
					(KIND): (N): OBJ & {metadata: labels: Labels}
				}
			}
			if Robot {
				for KIND, OBJS in MC.robot for N, OBJ in OBJS {
					(KIND): (N): OBJ & {metadata: labels: Labels}
				}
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
					if Takes["machines-api"] {
						script: MachinesScript
						env:    MachinesEnv
					}
					if !Takes["machines-api"] {
						script: SetupScript
					}
				}).job
			}

			// The atespace and its access policy as an Atespace, which the
			// platform controller reconciles, where the pin gate is on
			// (PlatformController.atespaces): the policy's owner is
			// ProjectClient, and machines-api's ServiceAccount is editor where
			// the claim opts in, as SetupPolicy has them. The controller creates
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
			// agree on the policy, so neither undoes the other: the Job replaces
			// the policy only where it disagrees with the claim about the
			// Machines API, and the controller then finds every binding it
			// names. Without the Job, nothing takes machines-api's binding out
			// of the policy of a claim that opts out after opting in: the
			// controller adds a missing binding and leaves the rest.
			if PlatformController.atespaces.enabled {
				Atespace: (NAME): {
					metadata: {
						namespace: PlatformController.atespaces.namespace
						labels:    Labels
					}
					spec: {
						owners: ["user:\(ProjectClient)"]
						if OptedIn {
							editors: [MA.principal]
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
					rules: [ShimAtespace.rule]
				}
			}
		}

		// What a claim that opts in to the Machines API stands for
		// (#Project.machinesAPI), beside the server's editor binding in
		// the atespace's policy (SetupPolicy, above). Its AppProject refuses
		// the server's kinds, Release and Machine, as every claim's does, since
		// neither is on its list (below). The app is the claim, by its name.
		if OptedIn {
			// The app's deploy account, the one ServiceAccount the server
			// takes a token for (interview Q26): `kubectl machines token`
			// asks the TokenRequest API for one with the server's audience,
			// and the token's namespace is the app it may act on. No pod
			// runs as it, and it holds no grant: the server acts under its
			// own account.
			ServiceAccount: (MA.appServiceAccount): metadata: {
				namespace: NAME
				labels:    Labels
			}

			// Who may mint that token: the owner group, by this grant.
			// Being able to mint it is the proof of ownership (the
			// project's section 3). The owners' admin may well include it,
			// but this grant names the one account, so it does not rest on
			// what the built-in roles aggregate. The editors' edit
			// (#ProjectRoleAccess) mints any ServiceAccount's token in the
			// namespace, and runs pods as any of them, so an editor can mint
			// this one too, and deploy the app: edit is meant to write the
			// namespace's workloads, and no role that creates pods there
			// can be kept from a ServiceAccount there. The viewer group is
			// bound to nothing in Kubernetes, so a viewer cannot.
			Role: "\(MA.server)-token": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				rules: [{
					apiGroups: [""]
					resources: ["serviceaccounts/token"]
					resourceNames: [MA.appServiceAccount]
					verbs: ["create"]
				}]
			}
			RoleBinding: "\(MA.server)-token": {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     "\(MA.server)-token"
				}
				subjects: [{
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Group"
					name:     Groups.owner.claim
				}]
			}

			// The app's one Secret, which holds its secrets (the project's
			// section 8), rendered here, Opaque and with no data, so that it
			// exists before the server first writes to it and the server
			// needs no create. A create of Secrets cannot be confined to a
			// name, since the name is in the body, nor to a type: with one,
			// the server could make this Secret a
			// kubernetes.io/service-account-token for ate-client and read
			// back a token that owns the atespace. A Secret's type is
			// immutable, so update and patch cannot do that to this one.
			// machines-api writes the data; the claim's registry entry has
			// Argo CD ignore it (#ProjectRegistrations, collections.cue),
			// and server-side apply, with no data in the manifest, leaves
			// the server's fields alone. Prune=false,Delete=false, so
			// opting out or removing the claim leaves the app's secrets,
			// as the generated Secrets are left (#GeneratedSecret).
			Secret: (MA.appSecret): {
				apiVersion: "v1"
				metadata: {
					namespace: NAME
					labels:    Labels
					annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				}
				type: "Opaque"
			}

			// The server's access to the namespace, and to no other: its
			// Release and Machine objects, get, update and patch of the
			// app's one Secret by name, and get of the app's ServiceAccount
			// by name, whose UID the server compares with the UID a token
			// carries, so a token of an account deleted or created again is
			// refused (machines-api's internal/server/account.go). No create,
			// list or delete of Secrets, and no list or watch of
			// ServiceAccounts.
			Role: (MA.server): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				rules: [
					{
						apiGroups: [MA.group]
						resources: MA.resources
						verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
					},
					{
						apiGroups: [MA.group]
						resources: [for R in MA.resources {"\(R)/status"}]
						verbs: ["get", "update", "patch"]
					},
					{
						apiGroups: [""]
						resources: ["secrets"]
						resourceNames: [MA.appSecret]
						verbs: ["get", "update", "patch"]
					},
					{
						apiGroups: [""]
						resources: ["serviceaccounts"]
						resourceNames: [MA.appServiceAccount]
						verbs: ["get"]
					},
					// The repositories the image copy makes in the claim's
					// organization, public, beside the claim's own
					// (MachinesAPI.imageCopy): get and create, never update
					// or delete.
					if MA.imageCopy.enabled && Quay.enabled {
						apiGroups: ["quay.holos.run"]
						resources: ["repositories"]
						verbs: ["get", "create"]
					},
					// The app's data services, the Services the server
					// writes tls_passthrough rules for, and their
					// EndpointSlices, whose writer it checks
					// (MachinesAPI.dataServices): get and list, never a
					// write. A list cannot be confined to names.
					if MA.dataServices.enabled {
						apiGroups: [""]
						resources: ["services"]
						verbs: ["get", "list"]
					},
					if MA.dataServices.enabled {
						apiGroups: ["discovery.k8s.io"]
						resources: ["endpointslices"]
						verbs: ["list"]
					},
				]
			}

			// The data ports of the namespace answer Substrate's egress
			// gateway, which relays Machines' TLS to data services, and
			// the namespace's own workloads, such as a CNPG Cluster's
			// replicas (MachinesAPI.dataServices): ztunnel refuses them to
			// the pods of every other namespace, and to every plaintext
			// caller. It cannot tell one actor from another: the gateway's
			// identity carries every atespace's actors, so an actor of any
			// atespace whose egress policy names a data service of this
			// namespace passes it, and only the data service's own TLS and
			// credentials stand in its way. A deny on the data ports alone,
			// so the CNPG operator's plaintext calls to an instance's
			// status port, and every other port, are as before.
			if MA.dataServices.enabled {
				AuthorizationPolicy: (MA.dataServices.policy): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						action: "DENY"
						rules: [{
							from: [{source: {
								notPrincipals: [MA.dataServices.egressPrincipal]
								notNamespaces: [NAME]
							}}]
							to: [{operation: ports: [for DP in MA.dataServices.ports {"\(DP)"}]}]
						}]
					}
				}
			}
			RoleBinding: (MA.server): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     MA.server
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      MA.server
					namespace: MA.namespace
				}]
			}

			// The app's repository in the claim's organization, named for
			// the app. Public, since atelet pulls anonymously, and a
			// repository Quay makes on a push is private. Orphan, as the
			// organization is, so opting out or removing the claim leaves
			// the images in Quay. claimMachinesAPI has already refused a
			// claim that opts in on a cluster without Quay.
			if Quay.enabled {
				Repository: (NAME): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						name:            NAME
						organizationRef: NAME
						visibility:      "public"
						description:     "The app \(NAME), which machines-api deploys."
						deletionPolicy:  "Orphan"
						credentialsSecretRef: name: Quay.credentials.controller
					}
				}
			}
		}

		// The claim's zone on the ingress Gateway, *.<claim>.<domain>
		// (IngressGateway.claimed), which every claim has, with a route or a
		// binding or neither. Here rather than in a product's component
		// because the claim's route and every product bound to it have their
		// hostnames in the same zone, and share the listener and the
		// certificate. The pattern is the atespace's on the shim, above, in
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
			// (IngressGateway.listenerSets). Its routes are the claim's own
			// and the bound products', in the claim's namespace
			// (Zone.parentRef).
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
			// callback, with PKCE, as a Planboard board's is. It gets the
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
			// get past sign-in. A DENY, so an ALLOW policy beside it, such as
			// one a bound claim's owner may sync, cannot open it again. The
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
			let W = T.worker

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

			// The machine identity: one confidential client a claim, with a
			// service account, which gets an access token for itself with
			// the client credentials grant. Full scope off and the audience
			// temporal, so the token's aud is temporal alone, and the
			// permissions claim from its service account user's groups, as
			// the temporal clients write it. Its token lives 15 minutes.
			// No redirect and no standard flow: it signs nobody in. The
			// controller generates the secret once and delivers it to
			// W.secret here, owned by the Client.
			Client: (W.client): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					clientId:            W.client
					type:                "confidential"
					description:         "The Temporal workers of the project \(NAME)"
					instanceRef:         PlatformController.instance
					standardFlow:        false
					serviceAccounts:     true
					secretRef:           W.secret
					fullScopeAllowed:    false
					accessTokenLifespan: T.token.lifespan
					audiences: [Temporal.authorization.audience]
					userAttributeClaims: [{
						attribute:   Temporal.authorization.attribute
						claim:       Temporal.authorization.permissionsClaim
						aggregate:   true
						multivalued: true
					}]
				}
			}

			// The workers' group, beside the role groups under
			// /projects/<claim>, with the worker and write roles on the
			// claim's namespace, and the client's service account user in
			// it, alone.
			Group: (W.group.resource): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					path:        W.group.path
					instanceRef: PlatformController.instance
				}
			}
			for V in W.permissions {
				let ROLE = strings.SplitN(V, ":", 2)[1]
				GroupAttribute: "\(NAME)-temporal-workers-\(ROLE)": {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						groupRef: name: W.group.resource
						instanceRef: PlatformController.instance
						key:         Temporal.authorization.attribute
						value:       V
					}
				}
			}
			GroupMembership: (W.group.resource): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					instanceRef: PlatformController.instance
					groupRef: name: W.group.resource
					serviceAccountMembers: [{clientRef: name: W.client}]
				}
			}

			// The token. External Secrets' Webhook generator reads only a
			// Secret labelled external-secrets.io/type: webhook, and the
			// controller delivers the client's secret unlabelled, so a
			// scoped store (#ScopedSecretStore) copies it, in this
			// namespace, into W.webhookSecret with the label; the store's
			// Role may get the delivered Secret and nothing else.
			(#ScopedSecretStore & {
				name:      W.store
				namespace: NAME
				source:    NAME
				secrets: [W.secret.name]
			}).resources
			ExternalSecret: (W.webhookSecret): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {kind: "SecretStore", name: W.store}
					target: {
						name:           W.webhookSecret
						creationPolicy: "Owner"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Merge"
							metadata: labels: "external-secrets.io/type": "webhook"
						}
					}
					dataFrom: [{extract: key: W.secret.name}]
				}
			}

			// The generator POSTs the client credentials grant to the
			// realm's token endpoint through the ingress gateway, which it
			// trusts by the private root in trust-manager's ConfigMap here,
			// and keeps Keycloak's whole JSON answer, every key of which
			// becomes a key of the generated data.
			Webhook: (T.token.secret): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					url:     "\(Keycloak.issuer)/protocol/openid-connect/token"
					method:  "POST"
					timeout: "10s"
					headers: "Content-Type": "application/x-www-form-urlencoded"
					body: "grant_type=client_credentials&client_id=\(W.client)&client_secret={{ index .client \"\(W.secret.key)\" | urlquery }}"
					caProvider: {
						type: "ConfigMap"
						name: PrivateCA.bundle
						key:  PrivateCA.bundleKey
					}
					secrets: [{
						name: "client"
						secretRef: {name: W.webhookSecret, key: W.secret.key}
					}]
					result: {}
				}
			}

			// Every refresh, a new token from the generator, of which the
			// Secret keeps access_token alone, under T.token.key. Refreshed
			// every 5 minutes, a third of its life, so a worker that reads
			// the Secret again holds one with at least 10 minutes left.
			// Beside it, under T.token.caKey, the private root, which the
			// template copies from trust-manager's ConfigMap here with every
			// refresh: the worker controller's Connection takes its CA from
			// a Secret's ca.crt alone (tls.caCertSecretRef), and mounts that
			// Secret into every worker pod it makes. So every refresh now
			// needs that ConfigMap: without it, or without its key, the
			// template fails, the ExternalSecret reports the error, and the
			// Secret keeps its last token until the token expires. The
			// Secret's type stays Opaque, which the controller's API-key
			// mode requires of it.
			ExternalSecret: (T.token.secret): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					refreshInterval: T.token.refreshInterval
					target: {
						name:           T.token.secret
						creationPolicy: "Owner"
						template: {
							engineVersion: "v2"
							mergePolicy:   "Replace"
							type:          "Opaque"
							data: (T.token.key): "{{ .access_token }}"
							templateFrom: [{configMap: {
								name: PrivateCA.bundle
								items: [{key: T.token.caKey, templateAs: "Values"}]
							}}]
						}
					}
					dataFrom: [{sourceRef: generatorRef: {
						apiVersion: "generators.external-secrets.io/v1alpha1"
						kind:       "Webhook"
						name:       T.token.secret
					}}]
				}
			}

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
					audience:    Temporal.authorization.audience
					tokenSecret: T.token.secret
					tokenKey:    T.token.key
					caConfigMap: PrivateCA.bundle
					caKey:       PrivateCA.bundleKey
				}
			}
		}

		// The creator client previews-worker (MachinesAPI.creatorClient,
		// the Preview_Environments planning project, interview Q25): in
		// the workflows' static claim's namespace on the one cluster it
		// names, the confidential client with a service account, which
		// gets an access token for itself with the client credentials
		// grant, as a Temporal worker's does. Full scope off and the
		// audience machines-api, the login client's, so the token's aud is
		// machines-api alone and its azp previews-worker, which
		// machines-api tells from a person's by azp. No redirect and no
		// standard flow: it signs nobody in. The controller generates the
		// secret once and delivers it to <client>-oidc here, owned by the
		// Client, so the claim's workers alone mint its token. An exception
		// to ADR 0002, beside Temporal's (Amendment, 2026-12-05).
		let CC = MachinesAPI.creatorClient
		if NAME == CC.claim && Cluster.name == CC.cluster {
			Client: (CC.name): {
				metadata: {
					namespace: NAME
					labels:    Labels
				}
				spec: {
					clientId:        CC.name
					type:            "confidential"
					description:     "The layer workflows' identity at machines-api, from the project \(NAME)"
					instanceRef:     PlatformController.instance
					standardFlow:    false
					serviceAccounts: true
					secretRef: {
						name: "\(CC.name)-oidc"
						key:  "client-secret"
					}
					fullScopeAllowed:    false
					accessTokenLifespan: CC.lifespan
					audiences: [CC.audience]
				}
			}

			// The layer workflows' worker (MachinesAPI.creatorClient.worker):
			// the root of the cluster whose machines-api takes the client,
			// which the worker trusts for that address alone, and the
			// WorkerDeployment, which the claim's people, with view, cannot
			// write. It runs under the worker controller with the claim's
			// Connection, reads its Temporal token from the file the
			// controller mounts, and mints its machines-api token from the
			// client's Secret, mounted as a directory. fly writes its state
			// to /tmp, an emptyDir, and the root file system is read-only.
			let W = CC.worker
			if P.temporal && Takes["temporal-worker-controller"] {
				ConfigMap: (W.caConfigMap): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					data: "ca.crt": ClusterRoots[W.target]
				}
				WorkerDeployment: (W.name): {
					metadata: {
						namespace: NAME
						labels:    Labels
					}
					spec: {
						replicas: 1
						workerOptions: {
							connectionRef: name: (Temporal.#Claim & {name: NAME}).connection
							temporalNamespace: NAME
						}
						rollout: strategy: "AllAtOnce"
						// A build is pinned to its version and runs for up to
						// a few hours; the old version's pod stays until its
						// runs close, then 15 minutes, so a rollout costs the
						// quota one extra pod for that long.
						sunset: {
							scaledownDelay: "15m"
							deleteDelay:    "24h"
						}
						template: {
							metadata: labels: app: W.name
							spec: {
								automountServiceAccountToken: false
								securityContext: {
									runAsNonRoot: true
									runAsUser:    65532
									fsGroup:      65532
									seccompProfile: type: "RuntimeDefault"
								}
								containers: [{
									name:  "worker"
									image: W.image
									env: [
										{name: "PREVIEWS_MACHINES_API", value: "https://\(W.host)"},
										{name: "PREVIEWS_MACHINES_CA_FILE", value: "/etc/previews/\(W.target)-ca/ca.crt"},
										{name: "PREVIEWS_ORG", value: W.org},
										{name: "PREVIEWS_APP_DOMAIN", value: W.appDomain},
										{name: "PREVIEWS_TOKEN_URL", value: "\(CC.issuer)/protocol/openid-connect/token"},
										{name: "PREVIEWS_CLIENT_ID", value: CC.name},
										{name: "PREVIEWS_CLIENT_SECRET_FILE", value: "/etc/previews/oidc/client-secret"},
										{name: "PREVIEWS_WORK_DIR", value: "/tmp/previews"},
									]
									resources: {
										requests: {cpu: "100m", memory: "256Mi"}
										limits: {cpu: "1", memory: "1Gi"}
									}
									securityContext: {
										allowPrivilegeEscalation: false
										readOnlyRootFilesystem:   true
										runAsGroup:               65532
										capabilities: drop: ["ALL"]
									}
									volumeMounts: [
										{name: "oidc", mountPath: "/etc/previews/oidc", readOnly: true},
										{name: "target-ca", mountPath: "/etc/previews/\(W.target)-ca", readOnly: true},
										{name: "tmp", mountPath: "/tmp"},
									]
								}]
								volumes: [
									// 0440: the file is root's, its group the pod's
									// fsGroup, 65532, which the worker runs as, so
									// the worker reads it and nothing else may.
									// 0400 would leave it to root alone: the
									// kubelet does not chown a secret to runAsUser.
									{name: "oidc", secret: {secretName: "\(CC.name)-oidc", defaultMode: 0o440, items: [{key: "client-secret", path: "client-secret"}]}},
									{name: "target-ca", configMap: name: W.caConfigMap},
									{name: "tmp", emptyDir: sizeLimit: "2Gi"},
								]
							}
						}
					}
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
		// that Argo CD shows a workload's pods (#ProjectVisibleKinds), and, where
		// the claim is bound, the kinds its products' project buckets render, such
		// as Istio's AuthorizationPolicy and RequestAuthentication for Planboard.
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
		// hostname, another claim's app's among them (MachinesAPI.requestPath),
		// and a ServiceEntry or VirtualService is exported to the whole mesh;
		// Istio's extensions and telemetry kinds, which act on the proxies,
		// a bound claim's waypoint among them; Substrate's WorkerPool, whose
		// workers run privileged; Argo CD's kinds; and machines-api's Release
		// and Machine, which only the server writes. The claim's own
		// manifests are checked against #ProjectKinds at the render
		// (claimManifests), so this is what enforces a list in the cluster, for
		// whatever reaches the Application past the render.
		//
		// Where the claim is bound, the owner group also has a role here,
		// owner, so an owner can work on the claim's Application in Argo
		// CD (OwnerPolicies, below). The role's groups field maps the group
		// to it, not a line in the argocd component's policy.csv: Argo CD
		// loads a project role's policies only for this AppProject's own
		// objects, so the role can grant nothing beyond the claim's
		// Applications, and removing the claim removes the grant with it.
		// Argo CD checks the policy strings only when a project changes
		// through its API, not when this is synced, so OwnerPolicies must
		// be right as rendered.
		// The group is the full path the groups claim carries, as the
		// RoleBinding's subject is, since Argo CD compares the two as
		// strings.
		//
		// update lets the owner point the Application at any path in the
		// repository, at any commit signed as above, with Helm parameters or
		// Kustomize patches of their own, such as a vendored chart's with
		// only the objects they choose, so this AppProject is all that
		// bounds what the owner can sync: any namespaced object of a kind
		// it allows. A Helm value file by URL would get past the signed
		// commits, so on a cluster with a binding Argo CD allows none
		// (components/argocd). Where the claim is bound to Planboard, its
		// AuthorizationPolicy and RequestAuthentication are on the list: the two
		// the product leaves in the claim's directory are what the owner is meant to edit, live
		// with kubectl while self-heal is off (components/istio-base, the
		// ClusterRole istio-security-admin), or through Argo CD. It also lets
		// the owner replace a policy of the platform's in the namespace, such
		// as planboard-waypoint, by syncing one of the same name, or add an
		// ALLOW policy beside it; the Substrate shim's rule for the board
		// still admits only the claim's groups, so the effect stays inside
		// the owner's own product.
		//
		// Wave -1, so it exists before the Application that names it.
		AppProject: (NAME): {
			metadata: {
				namespace: ArgoCD.namespace
				labels:    Labels
				annotations: "argocd.argoproj.io/sync-wave": "-1"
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
				if Bound {
					roles: [{
						name:        "owner"
						description: "The owners of the project \(NAME)"
						policies: [for X in OwnerPolicies {
							"p, proj:\(NAME):owner, \(X.resource), \(X.action), \(NAME)/*, allow"
						}]
						groups: [Groups.owner.claim]
					}]
				}
			}
		}

		// The project's Application, in its AppProject, syncing its own
		// directory (Directory, the second artifact below) from the
		// cluster's source into its namespace, as the platform's Applications do
		// (components/argocd-apps): automated, with prune and selfHeal,
		// server-side, and retried. No resources-finalizer, as theirs have
		// none, so deleting it leaves what it synced.
		Application: (NAME): {
			metadata: {
				namespace: ArgoCD.namespace
				labels:    Labels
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
					automated: {
						prune:    true
						selfHeal: true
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
	// something to be Synced and Healthy with, beside what the products bound
	// to the claim leave to its owner (#ProductComponent), and the claim's own
	// manifests, from projects/<claim>/ (OwnManifests, below).
	//
	// On a claim that opts in to the Machines API it also tells `kubectl
	// machines` (holos-run/machines-api) where the service is, so the owner
	// types an app's name and nothing else: machinesAPIURL, the one base URL
	// of every plane flyctl calls; machinesAPIOrganization, the slug of the
	// server's one organization, for FLY_ORG; and machinesAPIAudience and
	// machinesAPIServiceAccount, the audience and the account the plugin asks
	// the TokenRequest API for; and, with the server on the apps' request
	// path, machinesAPIAppDomain, the domain an app answers in, for
	// `kubectl machines proxy`. On a cluster whose registry is plain it
	// names the registry the claim's images are under. The owners are admin
	// in the namespace, so they can read it; nothing in it is secret.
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
				if OptedIn {
					machinesAPIURL:            MA.url
					machinesAPIOrganization:   MA.organization
					machinesAPIAudience:       MA.audience
					machinesAPIServiceAccount: MA.appServiceAccount
					// The domain the app answers in, <app>.<domain>, for
					// `kubectl machines proxy`, once the server is on the
					// request path.
					if MA.requestPath {
						machinesAPIAppDomain: MA.appDomain
					}
				}
			}
		}
	}

	// artifacts are the project component's: the claim's objects in the
	// platform's Application, project-<claim>, and its own directory.
	artifacts: [
		(#ResourcesArtifact & {resources: platform}).artifact,
		(#ResourcesArtifact & {
			directory: Directory
			generated: "project-resources.yaml"
			resources: own
		}).artifact,
	]
}

// #ClaimPlaceholderRender is #ClaimRender's input for the placeholder claim
// (#ClaimPlaceholder, collections.cue) on this cluster. Its name and its owner
// pass the checks a claim of the collection passes for its own: the name is a
// #Name, and is free of every reserved name but its own (Projects.#Available);
// the claim is a #Project; the owner's username and email are a #Username and
// an #Email, and the username is no service user's (Projects.#PersonName,
// every check of Projects.#Person but the refusal of this username). The name
// also carries the Machines API's check (#ClaimMachinesAPI, collections.cue),
// so the placeholder, which opts in, refuses to render on a cluster without
// Substrate, the shim, machines-api and Quay. The owner is neither one of the
// site's owners nor in the people collection, so the claim renders their User,
// whose passwordSecretRef names seabank-user-<username>, the Secret
// keycloak-realm generates for a member of a claim of the collection. It
// generates none for the placeholder, which is outside the collection, so no
// cluster has that Secret. It has no bindings and no manifests of its own.
//
// What a claim's render reads from the rest of the collection is no part of
// this, and #ClaimRender's inputs bindings and manifests say what that is.
//
// #creatorKnown makes the owner a person the platform knows, as an App's
// creator is (#AppDefinition, app.cue): someone with a login on the cluster,
// whose User is keycloak-realm's, so the claim renders no User of its own and
// its ReferenceGrant names no password Secret. holos-controller finds a member
// by email. It is false for the test of the placeholder itself.
#ClaimPlaceholderRender: {
	#creatorKnown: *false | bool
	let PH = #ClaimPlaceholder
	let OWNER = PH.owner
	let CLAIM = claim
	name: PH.name & proj.#Name & Projects.#Available & (#ClaimMachinesAPI & {
		cluster: Cluster.name
		"name":  PH.name
		"claim": {ownerAccess: CLAIM.ownerAccess, machinesAPI: CLAIM.machinesAPI}
	}).out
	claim: proj.#Project & {
		"name": PH.name
		clusterSelector: matchLabels: "holos.run/cluster-name": Cluster.name
		owners: (OWNER.email): username:                        OWNER.username
		machinesAPI: true
	}
	members: {
		owner: (OWNER.email): {
			username: OWNER.username & proj.#Username & Projects.#PersonName
			email:    OWNER.email & proj.#Email
			platform: false
			person:   #creatorKnown
			account: {
				username:  OWNER.username
				email:     OWNER.email
				firstName: OWNER.firstName
				lastName:  OWNER.lastName
				secret:    "\(Brand.slug)-user-\(OWNER.username)"
			}
		}
		editor: {}
		viewer: {}
	}
	bindings: []
	manifests: {}
}
