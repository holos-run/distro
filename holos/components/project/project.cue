package holos

// project renders one ProjectClaim, projects.<project> (projects/), as the
// component project-<project>: the registry adds one per claim, each from
// this directory with the parameter project (collections.cue), a cluster
// takes the claims that select it (clusterProjects), and argocd-apps gives
// each an Application in the platform AppProject. The claim is a few lines of
// CUE, and this is everything it stands for, which #ClaimRender
// (claim.cue, beside this file) renders, and where each name this comment
// gives as below is:
//
//   - the project's namespace, named for it, in the mesh;
//   - its owner, editor and viewer groups in the realm, the user of each of
//     its owners, editors and viewers, and their membership in the groups;
//   - on a cluster that runs Quay, its Quay organization, with a team synced
//     from each group;
//   - the RoleBindings that give the owner group ownerAccess, admin by
//     default, and the editor group edit, in the namespace, and nowhere else
//     (#ProjectBoundRoles and #ProjectRoleAccess, collections.cue);
//   - the namespace's ResourceQuota and LimitRange, from the cluster's
//     claimQuota and the claim's quota (Quota, below);
//   - its Argo CD AppProject, confined to the namespace and to the kinds of
//     #ProjectKinds (manifests.cue), and its Application, which syncs the
//     project's own directory in deploy/, where the claim's own manifests
//     from projects/<claim>/ are copied (OwnManifests), and, where it is
//     bound, a role in the AppProject for its owners;
//   - on a cluster that names substrate and substrate-shim, its Substrate
//     atespace, named for it, and the atespace's route through the Substrate
//     shim, https://<actor>.<project>.ate.<domain> (ShimAtespace, below);
//   - its zone on the ingress Gateway, *.<project>.<domain>, where its route
//     and the products bound to it have their hostnames: a ListenerSet and a
//     wildcard, with the wildcard's own approval (Zone, below).
//   - where it declares a route (#Project.route), the route on its zone, an
//     oauth2-proxy of its own in front of the workload, the proxy's public
//     Keycloak client, and the mesh policy that admits the gateway alone to
//     the proxy and the proxy alone to the workload (Route, below).
//   - where it opts in to the Machines API (#Project.machinesAPI), the app's
//     deploy ServiceAccount, machines-api's grants in the namespace and the
//     atespace, a public Quay repository named for the app (OptedIn, below),
//     and the service's URL, organization, audience and token account in
//     its ConfigMap project, for kubectl machines; and, where machines-api's
//     pin gate is on (MachinesAPI.claimObjects), the app label on its
//     Namespace and the app's objects of its own in machines-api's
//     namespace: its sign-in, the waypoint's check of its host and the
//     server's get on its robot Secret.
//   - where it opts in to Temporal (#Project.temporal), the Temporal roles of
//     its groups, its workers' confidential client, group and membership,
//     the token External Secrets refreshes from that client, and the
//     ConfigMap temporal (Temporal, claim.cue); the temporal component makes
//     its Temporal namespace (Temporal.claims).
//
// The owner and editor groups' claims and the owners' and editors' names
// reach holos-authenticator's allowlist from collections.cue
// (#ProjectBoundGroupClaims, #ProjectBoundMembers), so the same definition
// names the group a RoleBinding binds and the group the authenticator
// forwards. Where the authenticator's pin gate is on
// (PlatformAuthenticator.groupGrants), the claim also renders them as
// objects of its own: a GroupGrant in the authenticator's namespace and the
// impersonator's ClusterRole and ClusterRoleBinding for this claim.
//
// No Keycloak client for Quay: Quay syncs teams from the full group paths in
// the groups claim (interview Q65), not from a client's roles. A claim's
// clients are its route's sign-in's (ClaimRoute, components/project.cue) and,
// where it opts in to Temporal, its workers', temporal-worker-<claim>. No
// Secrets Manager project, seabank-prj-<project>, yet (Q64). No RBAC for the
// viewer group, which nothing in Kubernetes binds: its members reach the
// project's Quay organization, and what a product bound to the claim opens to
// them, such as the Planboard's board, and nothing else of it, and it does not
// join the allowlist (#ProjectBoundGroupClaims, collections.cue).
//
// Every kind's CRD comes from an earlier component: Group, User,
// GroupMembership, Organization and the security.holos.run ReferenceGrant
// from holos-controller, AppProject and Application from argocd, Certificate
// from cert-manager, CertificateRequestPolicy from approver-policy,
// ListenerSet and HTTPRoute from gateway-api, AuthorizationPolicy from
// istio-base. The Instance the Keycloak resources name is keycloak-realm's,
// and the Quay credential the Organization is reconciled with is quay's copy
// in the platform controller's namespace, which the Organization names.

// ProjectName is the claim this instance renders, the project parameter
// its registry entry passes (#ProjectRegistrations). Projects.#Unreserved
// refuses a name the platform uses, so a claim that takes one fails the
// render here. Without the parameter, as `cue vet ./...` evaluates this
// directory, it is empty and the instance renders nothing.
ProjectName: string | *"" @tag(project)

// NAME is also the claim's entry in claimSandboxClasses (collections.cue),
// which is its name where this cluster runs the sandbox class its runtime asks
// for and otherwise conflicts with a sentence naming the claim, the class and
// the cluster, so a claim this cluster cannot run fails the render here, with
// that sentence, binding or no binding. Every NAME below is under
// ProjectName != "", so cue vet never looks up the empty name.
//
// It is also the claim's entry in claimMachinesAPI (collections.cue), which
// conflicts in the same way for a claim that opts in to the Machines API on a
// cluster that does not run Substrate, the shim and machines-api, and in
// claimTemporal (collections.cue), which conflicts for a claim that opts in to
// Temporal on a cluster that does not take temporal, or whose name is too long
// for the namespace Job.
//
// It is also the claim's entry in claimQuotas (collections.cue), which
// conflicts in the same way for a claim that asks for a quota figure above the
// cluster's cap, with whom to ask.
//
// And it is the claim's entry in claimManifests (manifests.cue), which
// conflicts with a sentence naming each file of the claim's own manifests
// that holds what a claim may not sync, on every cluster the claim lands on,
// and in ClaimRoute.check (components/project.cue), which conflicts with a
// sentence naming what is wrong with the claim's route.
//
// And first it is the claim's entry in claimNames (collections.cue), which
// conflicts with a sentence when a person on the cluster has the claim's name
// as their username. Projects.#Unreserved refuses that name too, with only a
// bound, so the sentence comes ahead of it to say why.
let NAME = ProjectName & claimNames[Cluster.name][ProjectName] & Projects.#Unreserved & claimSandboxClasses[Cluster.name][ProjectName] & claimMachinesAPI[Cluster.name][ProjectName] & claimHolosAPI[Cluster.name][ProjectName] & claimTemporal[Cluster.name][ProjectName] & claimQuotas[Cluster.name][ProjectName] & claimManifests[ProjectName] & ClaimRoute.check[ProjectName]
let P = projects[NAME]

// Claimed is the claim's map of each role (#ProjectRoles).
let Claimed = {
	owner:  P.owners
	editor: P.editors
	viewer: P.viewers
}

// Members are the claim's members by role and then email, each checked against
// the realm's people (Projects.people, Projects.usernames and Projects.#Person),
// so a member whose username is another person's, who is one of the platform's
// people under another username, or who is a platform service user, fails the
// render, in whichever role they are named, and against the people collection
// (claimMembers, collections.cue), so a member who is neither a person there
// nor one of the site's owners fails it too, as does one whose username is not
// the person's. The checks are folded into email, which the role group's
// membership and the ConfigMap always render, so they hold for a member with
// no User too. platform is whether they are one of the site's owners, and
// person whether they are in the people collection on this cluster by their
// own selector; keycloak-realm renders the User of either, and neither has one
// rendered here. account is what their User sets (Projects.accounts).
let Members = {
	for ROLE in #ProjectRoles {
		(ROLE): {
			for EMAIL, O in Claimed[ROLE] {
				(EMAIL): {
					let USERNAME = O.username & Projects.usernames[EMAIL] & Projects.#Person
					username: USERNAME
					email:    EMAIL & Projects.people[USERNAME].email & claimMembers[Cluster.name][NAME][EMAIL]
					platform: Projects.people[USERNAME].platform
					person:   Projects.people[USERNAME].person
					account:  Projects.accounts[USERNAME]
					if people[EMAIL] != _|_ {username: people[EMAIL].username}
				}
			}
		}
	}
}

// PlaceholderTag renders the placeholder claim (#ClaimPlaceholderRender,
// claim.cue) in place of a claim of the collection, with
// -t placeholder=true and no project. Only a test does
// (holos/rendertest, TestClaimPlaceholder): the registry has no entry for it,
// so it is in no cluster's deploy/ tree.
PlaceholderTag: string | *"" @tag(placeholder)

// The claim's objects (#ClaimRender, claim.cue), from its name, the claim, its
// members, and the two inputs that a claim's render reads from beyond the
// claim and the cluster: its bindings on the cluster (clusterBindings,
// collections.cue) and its own manifests (projectManifests, manifests.cue).
if ProjectName != "" {
	let R = #ClaimRender & {
		name:    NAME
		claim:   P
		members: Members
		bindings: [for B in clusterBindings[Cluster.name] if B.project == NAME {B}]
		manifests: projectManifests[NAME]
	}
	holos: spec: artifacts: R.artifacts
}

if ProjectName == "" && PlaceholderTag == "true" {
	holos: spec: artifacts: (#ClaimRender & #ClaimPlaceholderRender).artifacts
}
