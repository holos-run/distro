package holos

import (
	"list"
	"regexp"
	"strconv"
)

// PlatformAuthenticator names the platform authenticator, the software
// holos-authenticator, which the holos-authenticator component installs, as
// the Argo CD Application <slug>-authenticator, in front of the Kubernetes
// API server at
// https://k8s.<domain> (overview §4): an Envoy external authorization server
// that verifies a person's Keycloak ID token and answers with the headers that
// make the request an impersonation of them, so Kubernetes RBAC does the rest.
// It runs behind a Gateway of its own (gateway, below), reached through the
// ingress Gateway's k8s listener, as the Substrate shim is (interview Q60).
// istiod reads provider for its mesh configuration, and ingress-gateway reads
// host and namespace for the listener. The identifier is brand-neutral, as a
// CUE identifier cannot follow Brand; the names it holds are built from
// Brand.slug.
PlatformAuthenticator: {
	let Self = PlatformAuthenticator

	// version is the holos-run/authenticator release, and image its image,
	// the tag kept for the reader and the index digest the tag pointed to.
	// Releases are tagged v<version>, from 0.22.0 on, by the repository's
	// release workflow, with a build-provenance attestation.
	version: Cluster.pins.holosAuthenticator.version
	image:   "ghcr.io/holos-run/holos-authenticator:v\(version)@\(Cluster.pins.holosAuthenticator.digest)"

	// namespace holds the manager, its Backend and its ServiceAccounts, and
	// the Gateway and the Deployment istiod creates for it. It is in the
	// mesh: ztunnel enforces who may call the manager's gRPC port. The
	// gateway's pods opt out of ambient by themselves, as every gateway
	// istiod deploys does (istio.io/dataplane-mode: none).
	namespace: name
	// name is the distribution's name for it, <slug>-authenticator: its
	// namespace, its Argo CD Application (registry.cue, which builds the
	// same name, since the platform does not load this file), the manager's
	// Deployment, ServiceAccount and Service, and the extension provider's
	// name in istiod's mesh configuration, which the CUSTOM
	// AuthorizationPolicy names.
	name: "\(Brand.slug)-authenticator"
	// grpcPort is the manager's plaintext ext_authz gRPC port, its
	// --grpc-bind-address default.
	grpcPort: 9000

	// provider is the extension provider istiod's mesh configuration lists
	// (components/istiod): ext_authz over gRPC to the manager's Service.
	provider: {
		name:    Self.name
		service: "\(Self.name).\(Self.namespace).svc.\(Cluster.network.dnsDomain)"
		port:    grpcPort
	}

	// impersonator is the ServiceAccount whose token the manager mints with
	// the TokenRequest API and puts in the forwarded request's
	// Authorization header, the Backend's serviceAccountRef default. It may
	// impersonate users and groups by name, and nothing else.
	impersonator: "\(name)-impersonator"

	// host is the API server's public name, the Backend's spec.host, matched
	// exactly against :authority, and the gateway's listener hostname:
	// k8s.<ingressDomain>, so k8s.<cluster>.<privateDomain> by default
	// (the Cluster_Qualified_Hostnames planning project). The private zone's
	// *.<ingressDomain> record resolves it to the ingress Gateway.
	host: "k8s.\(IngressGateway.domain)"

	// gateway is the Gateway that terminates TLS for host and holds the
	// ext_authz policy, the Lua and the TLS to the API server. Like the
	// Substrate shim's, it has no address: the ingress Gateway's k8s
	// listener passes the connection through to its ClusterIP Service on
	// SNI, so none of its policy runs on the ingress Gateway.
	gateway: {
		// name is the Gateway's. istiod names the Deployment and the
		// ClusterIP Service it creates <name>-istio.
		name:    "k8s"
		service: "\(name)-istio"
		// serviceAccount is the one the Gateway's
		// gateway.istio.io/service-account annotation names and istiod
		// creates, and principal its mesh identity, the only one the
		// manager's gRPC port admits.
		serviceAccount: "k8s-gateway"
		principal:      "\(Istio.trustDomain)/ns/\(Self.namespace)/sa/\(serviceAccount)"
		// parameters is the ConfigMap the Gateway's
		// infrastructure.parametersRef names.
		parameters: "k8s-gateway"
	}

	// usernamePrefix is put in front of a token's preferred_username to make
	// the impersonated user's name (interview Q62): alice is oidc:alice, and
	// a realm user named system:admin would be oidc:system:admin, which holds
	// nothing.
	usernamePrefix: "oidc:"
	usernameClaim:  "preferred_username"

	// users are the realm's usernames the impersonator may impersonate, so
	// the people who may use kubectl at all: a token for anyone else is
	// verified, and the API server refuses the impersonation with 403. They
	// are the resourceNames of the impersonator's users rule, each with
	// usernamePrefix. Each is one of the platform's people, the site's
	// owners (Keycloak.users), whose Users keycloak-realm renders, or is an
	// owner or editor of a project on this cluster, whose claim creates or
	// adopts them (#ProjectBoundUsernames, collections.cue), each once. Where
	// the claims' own ClusterRoles alone name their owners and editors
	// (groupGrants.only), the site's owners alone.
	users: [...string]
	users: [for U, _ in {
		for U, _ in Keycloak.users {(U): true}
		if !groupGrants.only for U in #ProjectBoundUsernames[Cluster.name] {(U): true}
	} {U}]

	// groups are the groups, by the full path the groups claim carries
	// (Keycloak.groupsClaim), that the manager forwards and the impersonator
	// may impersonate: one list, the Backend's groupMapping.anyOf and the
	// resourceNames of the impersonator's groups rule, so the two cannot
	// drift apart. A group in a token but not here is dropped, and logged,
	// rather than refused: the API server refuses a whole request whose
	// groups include one the impersonator may not impersonate. Granting a
	// group something is a binding of its own, such as the cluster-admin
	// binding of owners in the holos-authenticator component, or the
	// RoleBindings of the owner and editor groups of each project on this
	// cluster in its namespace (components/project), whose claims the
	// ProjectClaim collection adds here (#ProjectBoundGroupClaims,
	// collections.cue) from the definition the RoleBindings' subjects are
	// made from. Where the claims' GroupGrants alone add them
	// (groupGrants.only), the site's owner group alone.
	groups: [...string]
	groups: list.Concat([[Keycloak.groups.owners.path], if !groupGrants.only {#ProjectBoundGroupClaims[Cluster.name]}])

	// backend is the name of the one Backend (components/holos-authenticator),
	// which a claim's GroupGrant names.
	backend: "kubernetes"

	// defaultPort is the pin gate for routing a Host with its scheme's
	// default port, k8s.<domain>:443, to the Backend for k8s.<domain>, as
	// client-go's in-cluster configuration sends it. released is whether the
	// pinned release does, 0.24.4 and later; before it such a request is
	// denied as an unknown host. Headlamp's in-cluster mode needs it
	// (Headlamp.inCluster).
	defaultPort: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\.([0-9]+)"#, version)
		let Minor = strconv.Atoi(V[2])
		released: strconv.Atoi(V[1]) > 0 || Minor > 24 || (Minor == 24 && strconv.Atoi(V[3]) >= 4)
	}

	// groupGrants is the pin gate for authenticator.holos.run's GroupGrant,
	// the kind that adds a group to the Backend's groupMapping.anyOf with an
	// object of its own, in place of an entry in groups, above (the
	// Claim_Records_On_KRO planning project).
	//
	// released is whether the pinned release has the kind, 0.23.0 and later.
	// enabled is released: every cluster runs the authenticator. Where it is
	// on, the component vendors the kind's CRD and the manager's Role reads
	// GroupGrants and writes their status, Argo CD checks a GroupGrant's
	// health from its Ready condition (components/argocd), each claim's
	// Application skips the dry run of a kind whose CRD is not established
	// yet (components/argocd-apps), and each claim
	// renders, in its platform Application (components/project), a GroupGrant
	// in this namespace naming its owner and editor groups, and a ClusterRole
	// and ClusterRoleBinding of its own that let the impersonator impersonate
	// those groups and its owners and editors, by name. Everywhere else the pin is all that
	// moves, and nothing renders differently.
	//
	// The step is additive: groups and users, above, keep each claim's
	// entries beside the claim's own objects, so no owner loses kubectl
	// between two syncs. only is the second step, the cluster's pin
	// holosAuthenticator.groupGrantsOnly, set in a change of its own once the
	// claims' objects are verified there
	// (the-shared-entries-and-the-hook-job-removed): groups and users then
	// keep the platform's own names alone, /platform/owners and the site's
	// owners, so the shared rules' resourceNames, which must never be empty,
	// stay non-empty, and the Backend's anyOf with them.
	groupGrants: {
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 23
		enabled:  released
		let P = Cluster.pins.holosAuthenticator
		only: enabled && [if P.groupGrantsOnly != _|_ {P.groupGrantsOnly}, false][0]
	}
}
