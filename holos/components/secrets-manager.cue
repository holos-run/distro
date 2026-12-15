package holos

import (
	"regexp"
	"strconv"
)

// SecretsManager names the Bank of the Salish Sea Secrets Manager (interview
// Q18), titled from Brand.name: the release the secrets-manager component
// runs, its namespace and URL, its Keycloak client, and the management
// namespaces it edits, seabank-org-platform and seabank-prj-platform, the
// second of which every per-namespace store (#ScopedSecretStore) reads from
// by default.
SecretsManager: {
	// version is the holos-run/secrets-manager release, and image its
	// distroless nonroot image, the tag kept for the reader and the index
	// digest the tag pointed to. v0.20.0's SPA sends the OIDC ID token as the
	// bearer (ADR 0002). v0.19.0 sent the OAuth access token, which the
	// server checks as an ID token whose aud must be the client ID;
	// Keycloak's access tokens carry no aud, so every call after login was
	// refused (Q53).
	version: Cluster.pins.secretsManager.version
	image:   "ghcr.io/holos-run/secrets-manager:v\(version)@\(Cluster.pins.secretsManager.digest)"

	// namespace holds the server. It is in the mesh, like keycloak's: the
	// gateway reaches it over HBONE, and it calls Keycloak at its public
	// URL, through the gateway, as any pod does.
	namespace: "secrets-manager"
	name:      "secrets-manager"
	// port is the server's plain HTTP port, behind the ingress gateway, which
	// terminates TLS as it does for Keycloak. /metrics is served on it too,
	// unauthenticated, so the route leaves it out (components/secrets-manager).
	port: 8080

	// url is the server's one public URL, its --origin, the base of its
	// OIDC redirect and of the SPA's post-logout redirect.
	url: "https://\(IngressGateway.hosts.secrets)"

	// appName is the product's name, its --app-name, which the SPA shows
	// as the page title and in its sidebar, and the description of its
	// Keycloak client. The release's default is Holos Secrets Manager.
	appName: "\(Brand.name) Secrets Manager"

	// clientId is the public client the SPA logs in through, which a
	// platform controller Client in the server's namespace creates in the
	// realm, unlike Keycloak.clients, which the realm import creates. It is
	// also the aud the server requires of every ID token, and the aud the
	// authenticator's Backend for the console requires
	// (PlatformAuthenticator.secretsManager).
	clientId: "secrets-manager"

	// rolesClaim is the claim the server reads a person's roles from, their
	// groups by full path, its --roles-claim, and the groups claim of the
	// authenticator's Backend for the console.
	rolesClaim: Keycloak.groupsClaim

	// labels are the server's pods' labels, which, in namespace, select
	// them: the only pods the NetworkPolicy on the authenticator's gateway
	// admits to the console's listener (components/holos-authenticator).
	labels: "app.kubernetes.io/name": name

	// owners is the group, by the full path the groups claim carries, that
	// alone may create organizations (Q55) and that owns the platform
	// organization and project. keycloak-realm makes it.
	owners: Keycloak.groups.owners.path

	// orgCreators are the groups, by full path, that may create
	// organizations: the server's --org-creator-roles, beside
	// --disable-org-creation, which takes the grant from everyone else, and
	// from 0.22.0 (rbac) the Kubernetes groups (PlatformAuthenticator.#Group)
	// the holos-org-creator and holos-namespace-creator ClusterRoles are
	// bound to. Empty, no one may: the flag is set empty, and nothing is
	// bound.
	orgCreators: [owners]

	// secretsRole is the ClusterRole holding the server's secrets verbs,
	// which a RoleBinding in each project namespace git renders grants it
	// there: the management project's alone, in management-namespaces. A
	// ProjectClaim renders no project here and so no RoleBinding (interview
	// Q64); that is the tech debt item
	// secrets-manager-project-for-each-projectclaim.
	secretsRole: "\(name)-secrets"

	// namespacePrefix is the server's --namespace-prefix, the distribution's
	// <slug>- in place of the release's default, holos-, in front of its
	// default org- and prj- prefixes, so every organization and project
	// namespace it manages, or makes in the UI, is <slug>-org-<name> or
	// <slug>-prj-<name>.
	namespacePrefix: "\(Brand.slug)-"

	// organizationPrefix and projectPrefix are the server's
	// --organization-prefix and --project-prefix defaults, org- and prj-,
	// kept, and metadataDomain its --metadata-domain default, holos.run, the
	// domain of the server's label and annotation keys, kept: it is the
	// software's, as the holos.run/* keys management-namespaces renders are,
	// and the admission policies' bindings select organizations and projects
	// by labels in it (rbac).
	organizationPrefix: "org-"
	projectPrefix:      "prj-"
	metadataDomain:     "holos.run"

	// platform is the management organization and project (Q54), under the
	// server's prefixes, namespacePrefix with org- or prj-:
	// seabank-org-platform and seabank-prj-platform. The SPA
	// lists projects only within an
	// organization, so the project carries the organization's label and the
	// organization is a namespace of its own. The server manages only
	// namespaces carrying its labels, so git renders both with them, with a
	// grant for owners, in the management-namespaces component. Platform
	// secrets are made in the project through the Secrets Manager and copied
	// out by per-namespace stores.
	platform: {
		organization: "platform"
		orgNamespace: "\(namespacePrefix)\(organizationPrefix)\(organization)"
		project:      "platform"
		namespace:    "\(namespacePrefix)\(projectPrefix)\(project)"
	}

	// rbac is the pin gate for the Secrets Manager's move from its own
	// access control, the share annotations, to Kubernetes RBAC
	// (holos-run/secrets-manager docs/authorization-modes.md,
	// docs/controller.md, docs/migration.md). released is whether the pinned
	// release has it, 0.22.0 and later. Where it is on, the component
	// vendors the release's ScheduledGrant CRD, holos ClusterRoles and
	// admission policies, writes their param, runs the controller, binds the
	// org creators, and gives the console the flags of the modes; everywhere
	// else the pin is all that moves, and nothing renders differently.
	rbac: {
		let Self = SecretsManager
		let V = regexp.FindSubmatch(#"^v?([0-9]+)\.([0-9]+)\."#, version)
		released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 22

		// mode is the install's authorization mode, the cluster's pin
		// secretsManager.authorizationMode, annotations where it is unset:
		// the console's --authorization-mode and the mode marker on the
		// param, which move together. In annotations and shadow the share
		// annotations decide and the console calls the API as its own
		// ServiceAccount (asServiceAccount); in kubernetes the API server
		// decides and the console calls it as the person, through the
		// authenticator's Backend for it (PlatformAuthenticator.secretsManager).
		let P = Cluster.pins.secretsManager
		mode: [if P.authorizationMode != _|_ {P.authorizationMode}, "annotations"][0]
		asServiceAccount: mode != "kubernetes"

		// param is the admission policies' param, a ConfigMap every
		// binding with a param names, and the console and the controller
		// read the mode marker from, the annotation marker. The policies'
		// bindings name secrets-manager/secrets-manager-policy themselves, so
		// the server's namespace is theirs.
		param: {
			namespace: Self.namespace & "secrets-manager"
			name:      "secrets-manager-policy"
			marker:    "\(metadataDomain)/authorization-mode"
		}

		// subjectPrefix is what the name of every person and group starts
		// with, the authenticator's prefixes (PlatformAuthenticator.#User and
		// #Group), which must be one: the param's subjectPrefix, which the
		// policies hold every RoleBinding to a holos role and every
		// ScheduledGrant to, and the console's and the controller's
		// --subject-prefix.
		subjectPrefix: PlatformAuthenticator.usernamePrefix & PlatformAuthenticator.groupsPrefix

		// console and controller are the users the API server knows the
		// console's and the controller's ServiceAccounts by, which the param
		// names and the policies exempt. The controller's name is the
		// release's: the controller fence policy names its user itself. Its
		// labels are its own, so neither the console's Service, nor the
		// NetworkPolicy that admits the console's pods to the
		// authenticator's listener for it, selects the controller's pods.
		console: user: "system:serviceaccount:\(Self.namespace):\(Self.name)"
		controller: {
			name: "\(Self.name)-controller"
			user: "system:serviceaccount:\(Self.namespace):\(name)"
			labels: "app.kubernetes.io/name": name
		}
	}
}
