// Package people is the people collection: one small file per person, keyed
// by email, which someone adds in a pull request with the manifests it
// renders. Everyone who signs in to a realm as a person, other than the site's
// owners (#Site.owners, clusters.cue), is here: every owner, editor and viewer
// a claim names, and anyone who needs a login and nothing more. A person is
//
//	// holos/people/my-person.cue
//	package people
//
//	people: "my.person@bank.internal": {
//		firstName: "My"
//		lastName:  "Person"
//	}
//
// and renders nothing by themselves: they are on a cluster where a claim that
// names them lands, or where their own clusterSelector selects it,
//
//	clusterSelector: matchLabels: "holos.run/cluster-name": "cartography"
//
// which puts them in the cluster's realm with a login and no access: a
// Keycloak User in the Instance's namespace, through the keycloak-realm
// component, and nothing else: no group, no RoleBinding and no entry in
// holos-authenticator's allowlist. So a person can log in to their cluster's
// realm and nothing grants them anything, until a claim or a group names them,
// and they reach only what admits any realm user (README.md, People). On a
// cluster neither selects they do not exist, as a claim leaves no trace on a
// cluster it does not select.
//
// A claim names a person as it names anyone, by email, as an owner, an editor
// or a viewer, and a claim may name nobody else but the site's owners: an email
// that is neither fails cue vet (claimMembers, collections.cue). A member who is
// a person on the cluster through their own selector is adopted: the claim
// renders them no User, since keycloak-realm's exists and a second resource
// would contend for it, and they join the role's group through the claim, and
// the allowlist too if they are an owner. Any other member renders a User in
// the claim's namespace (Projects, components/project.cue, README.md, Adding a
// person). Either User carries the person's firstName and lastName, so
// Keycloak's profile form never stops their first login.
//
// Every person signs in with a password the cluster generates for them, once
// per cluster, in the Secret <slug>-user-<username> in keycloak, unless they
// name an upstream identity provider, identityProvider, through which they
// sign in instead: then no password is generated, and their User links the
// realm's user to the provider (Projects.accounts, components/project.cue).
//
// It is a package of its own, beside projects/, for the reason that one is:
// CUE loads only the root-level holos/*.cue files of package holos as ancestors
// of a component, so holos/collections.cue imports this package and binds
// people into the root, where clusterPeople evaluates each selector and
// Projects (components/project.cue) and keycloak-realm read the result. This
// package can see no cluster. It imports projects for what a person and a
// project's member share, so the two cannot drift: the shape of an email and a
// username, and the derivation of one from the other.
package people

import (
	"strings"

	proj "go.holos.run/distro/holos/projects"
)

// #Person is one person. A member's fields, email and username, are theirs
// too, with the same derivation (proj.#Owner), because a claim finds a person
// by email and the two must agree on the username: set it here when the email's
// local part does not give the right one, and in every claim that names them.
#Person: {
	proj.#Owner

	// firstName and lastName are the name their User sets in Keycloak. They
	// are required because the realm is: Keycloak's VERIFY_PROFILE form stops
	// a user with no name at first login.
	firstName!: strings.MinRunes(1)
	lastName!:  strings.MinRunes(1)

	// clusterSelector, if set, selects clusters the person exists on by
	// themselves, by their labels, as a claim's does (proj.#Project), with a
	// login and no access. Without one they exist only where a claim that
	// names them lands. A person on no cluster, named by no claim and with no
	// selector or one that selects no cluster, fails cue vet (personClusters,
	// collections.cue).
	clusterSelector?: proj.#ClusterSelector

	// identityProvider, if set, is the upstream identity provider they sign
	// in through, and no password is generated for them: their User gets
	// identityProviderLink instead of passwordSecretRef, so their first login
	// through the provider links to the user the platform made, by email.
	// That takes the realm's first-broker-login flow to trust the provider's
	// email, which is the realm's configuration and not this field's. Setting
	// it on someone who had a password leaves that password in Keycloak and
	// their Secret in keycloak, which are removed by hand (README.md, People).
	identityProvider?: #IdentityProvider
}

// #IdentityProvider is holos-controller's IdentityProviderLink: alias is the
// Keycloak identity provider's alias in the realm, and userId and userName
// the person's subject and username there, if known. Without userId the link
// is made by email at first login.
#IdentityProvider: {
	alias:     strings.MinRunes(1)
	userId?:   strings.MinRunes(1)
	userName?: strings.MinRunes(1)
}

// people is the collection, keyed by email. The key is unified into email,
// where #Email refuses a malformed one, as owners do: a pattern constraint on
// the key alone would skip it rather than fail.
people: [EMAIL=string]: #Person & {email: EMAIL}
