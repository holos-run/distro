package holos

import (
	"regexp"
	"strconv"
)

// Keycloak names the platform's one identity provider (interview Q11): the
// release the keycloak-operator component installs, the namespace it and the
// keycloak component share, and the issuer every token carries. Anything that
// trusts or calls Keycloak, such as the platform controller or an OIDC
// client, reads it here.
Keycloak: {
	// version is the Keycloak Operator's release and the server's: the
	// operator runs quay.io/keycloak/keycloak at its own version, so the two
	// move together.
	version: Cluster.pins.keycloak.version

	// images are the operator's and the server's, by index digest. The
	// release pins both by tag; the keycloak-operator component sets these
	// over them, so the Keycloak resource names no image and the two still
	// move together.
	images: {
		operator: "quay.io/keycloak/keycloak-operator:\(version)@\(Cluster.pins.keycloak.digests.operator)"
		server:   "quay.io/keycloak/keycloak:\(version)@\(Cluster.pins.keycloak.digests.server)"
	}

	// namespace holds the operator, the server and its database. The
	// keycloak-operator component renders it, in the mesh, since it comes
	// first in the registry.
	namespace: "keycloak"

	// name is the Keycloak resource's. The operator names the server's
	// StatefulSet after it and its Service <name>-service.
	name:    "keycloak"
	service: "\(name)-service"
	// port is the server's plain HTTP port, behind the ingress gateway.
	port: 8080

	// url is the server's one public URL, keycloak.<ingressDomain> at the
	// ingress gateway (IngressGateway.hosts, the Cluster_Qualified_Hostnames
	// planning project), which pods and the laptop resolve alike. A realm's
	// issuer is <url>/realms/<realm>. On a cluster that has moved to its
	// public names it is keycloak.<publicNames.domain> (PublicNames), and
	// still the only one: Keycloak has one issuer.
	url: IngressGateway.urls.keycloak

	// realm is the platform's realm, default, which the keycloak-realm
	// component imports and the platform controller reconciles, and issuer
	// is the iss every token from it carries. It is not part of Brand:
	// every distribution names its realm default, and the issuer's host
	// tells them apart, so a token's iss differs only by domain from one
	// vendor's distribution to another's (ADR 0002). The master realm holds
	// the bootstrap admin alone.
	realm:  "default"
	issuer: "\(url)/realms/\(realm)"

	// #IssuerOf is the issuer of cluster's realm, by the formula of issuer
	// above, for a cluster that trusts another's realm, such as marina's
	// machines-api trusting shipyard's for its creator client
	// (MachinesAPI.creatorClient). _issuerOf holds the formula to this
	// cluster's own issuer, so the two never drift apart.
	#IssuerOf: {
		cluster: string
		let C = clusters[cluster]
		let Domain = [
			if C.publicNames != _|_ if C.publicNames.issuer {C.publicNames.domain},
			C.ingressDomain,
		][0]
		out: "https://keycloak.\(Domain)/realms/\(realm)"
	}
	_issuerOf: issuer & (#IssuerOf & {cluster: Cluster.name}).out

	// groupsClaim is the claim the realm's groups client scope writes each
	// user's groups into, as full paths with a leading slash
	// (/platform/owners), in every client's tokens (interview Q6). A RoleBinding
	// to a group, an Argo CD policy line or a Kubernetes subject, names the
	// full path.
	groupsClaim: "groups"

	// groups are the realm's groups that other components grant something
	// to, by the full path the groups claim carries.
	groups: {
		// owners is the platform's owner group: Argo CD admins, and the
		// group the Substrate shim admits to the demo and kagent atespaces
		// (AteGateway). keycloak-realm makes it, named name in its
		// namespace, and puts the site's owners in it (users).
		owners: {
			name: "platform-owners"
			path: "/platform/owners"
		}
		// members is the group of the members of machines-api's
		// organization (Cluster.providers.machinesAPI.organizationMembers),
		// which the server's -oidc-member expression tests for. The
		// machines-api component makes it, on a cluster with
		// MachinesAPI.login.
		members: {
			name: "platform-members"
			path: "/platform/members"
		}
	}

	// users are the platform's people in the realm, by username: the owners
	// of the cluster's site (#Site.owners, clusters.cue), and nobody else.
	// keycloak-realm renders a User for each, with a generated password, and
	// puts each in groups.owners; PlatformAuthenticator.users lets each use kubectl,
	// and Quay.superUsers makes each a Quay superuser. Keyed by username, so
	// two owners whose emails give one username conflict here, and the
	// realm's render fails.
	users: [USERNAME=string]: {
		username:  USERNAME
		email:     string
		firstName: string
		lastName:  string
	}
	users: {
		for O in Cluster.site.owners {
			(O.username): {
				email:     O.email
				firstName: O.firstName
				lastName:  O.lastName
			}
		}
	}

	// clients are the realm's client IDs that other components name: the
	// realm import creates each of them.
	clients: {
		// kubectl is the public client a person logs in to kubectl through,
		// with the device grant or kubelogin's PKCE, and the audience of
		// its tokens. A deployment provider's login client is not here: the
		// provider's component makes it, with the provider's login audience
		// as its ID (#Platform.login, providers/apps), as machines-api's
		// does (MachinesAPI.login), so each provider's tokens carry an
		// audience no other provider accepts.
		kubectl: "kubectl"
		// argocd is Argo CD's public PKCE client (Q51).
		argocd: "argocd"
		// controller is the platform controller's confidential
		// service-account client, which it calls the admin API as.
		controller: "svc-\(Brand.slug)-controller"
	}
}

// PlatformController names the platform controller, the software
// holos-controller, which reconciles the realm's groups, memberships, users
// and clients from keycloak.holos.run resources: the holos-controller
// component installs it, as the Argo CD Application <slug>-controller, and
// keycloak-realm writes its Instance and credential. The identifier is
// brand-neutral, as a CUE identifier cannot follow Brand; the names it holds
// are built from Brand.slug.
PlatformController: {
	// version is the holos-run/controller release, tag v<version>, whose
	// CRDs and manifests the holos-controller component vendors.
	version: Cluster.pins.holosController.version
	// image is the release's image, the tag kept for the reader and the
	// index digest the tag pointed to when vendored.
	image: "ghcr.io/holos-run/holos-controller:v\(version)@\(Cluster.pins.holosController.digest)"

	// name is the distribution's name for it, <slug>-controller: its
	// namespace, its Argo CD Application (registry.cue, which builds the
	// same name, since the platform does not load this file), and the base
	// of its Deployment's, ServiceAccount's and RBAC's names
	// (components/holos-controller).
	name: "\(Brand.slug)-controller"

	// namespace holds the manager. It reads every credential Secret from
	// here, by the downward API's POD_NAMESPACE, whatever namespace the
	// resource naming the Secret is in.
	namespace: name

	// credentials is the Secret the manager calls Keycloak's admin API
	// with, the Instance's credentialsSecretRef, with keys clientId and
	// clientSecret.
	credentials: "\(name)-keycloak-creds"

	// instance is the Instance every keycloak.holos.run resource names,
	// in Keycloak's namespace, for the realm.
	instance: {
		name:      Keycloak.realm
		namespace: Keycloak.namespace
	}

	// atespaces is the pin gate for substrate.holos.run's Atespace, the kind
	// that makes a claim's atespace in place of the Sync-hook Job
	// (components/project, the Claim_Records_On_KRO planning project).
	//
	// released is whether the pinned release has the kind, 0.25.0 and later,
	// so the component vendors its CRD. enabled is released on a cluster
	// whose claims get an atespace (AteGateway.servesClaims): there the
	// manager runs the Atespace reconciler for Substrate's namespace alone,
	// with the trust bundle of the API's signer (components/holos-controller),
	// Substrate's API admits it and it may mint ate-client's token
	// (components/substrate), Argo CD checks an Atespace's health
	// (components/argocd), and each claim renders one (components/project).
	// Everywhere else the pin is all that moves, and nothing renders
	// differently.
	//
	// only is the second step, the cluster's pin
	// holosController.atespacesOnly, set in a change of its own once the
	// claims' Atespaces are verified Ready there
	// (the-shared-entries-and-the-hook-job-removed): each claim then renders
	// its Atespace alone, without the Sync-hook Job beside it.
	atespaces: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 25
		enabled:  released && AteGateway.servesClaims
		let P = Cluster.pins.holosController
		only: enabled && [if P.atespacesOnly != _|_ {P.atespacesOnly}, false][0]
		// adopt is whether the pinned release has the Atespace's spec.adopt,
		// 0.28.0 and later. From that release an atespace that exists in
		// Substrate and that the resource has not recorded as its own is a
		// Conflict unless spec.adopt is set, where before it was adopted
		// whoever made it. A claim then sets it (components/project, claim.cue),
		// since it takes over the atespace the hook Job made; an App does not
		// (app.cue), so an App named for another's atespace cannot take it.
		adopt: enabled && (strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 28)
		namespace: Substrate.namespace
		// serviceAccount is the account the reconciler calls the API as, a
		// bootstrap global owner, by TokenRequest (Substrate.client).
		serviceAccount: Substrate.client.serviceAccount
		// dir is where the manager has the trust bundle, as the Job does.
		dir: Substrate.atespaceSetup.dir
		// labels are the manager's pods', which the deploy base sets and
		// Substrate's API admits them by.
		labels: "control-plane": "controller-manager"
	}

	// groupAttributes is whether the pinned release has keycloak.holos.run's
	// GroupAttribute, 0.29.0 and later, so the component vendors its CRD and
	// its editor and viewer roles (components/holos-controller). The manager
	// starts its controller on every cluster that runs such a release, and
	// needs the CRD to start.
	groupAttributes: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 29
	}
}
