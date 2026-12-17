package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"list"
	"regexp"
	"strconv"
	"strings"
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

	// secretsRole is the ClusterRole holding the server's secrets verbs.
	// Before 0.23.0 (rbac.controllerBindsConsole) it is the distribution's,
	// and a RoleBinding in each project namespace git renders grants it
	// there: the management project's alone, in management-namespaces, so a
	// project made in the UI has no access to its secrets. From 0.23.0 it is
	// the release's secrets-manager-console-secrets, which the controller
	// binds to the server's ServiceAccount in every project Namespace, made
	// in git or in the UI, by the same name, and git binds it nowhere.
	secretsRole: [
		if rbac.controllerBindsConsole {"secrets-manager-console-secrets"},
		"\(name)-secrets",
	][0]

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

	// git are the organizations and projects git owns rather than the
	// console: their Namespaces and their grants, which
	// management-namespaces renders and Argo CD syncs. Today the management
	// organization and project alone (platform). From 0.22.0 their Namespaces
	// are the policy param's platformNamespaces (rbac.platform), so an
	// organization or project added here is one Argo CD may share from git,
	// and in the kubernetes mode each grant is a RoleBinding too
	// (#GitGrant).
	//
	// grants are the share-roles and share-users annotations, a list of
	// grants each, to a group by the full path the groups claim carries
	// (roles) or to a person by email (users); a project's defaultGrants are
	// its default-share-roles and default-share-users, the grants the
	// server, and from 0.22.0 the controller, puts on every Secret made in
	// it. An empty list renders no annotation.
	git: {
		organizations: [NAME=string]: {
			name:         NAME
			namespace:    "\(namespacePrefix)\(organizationPrefix)\(NAME)"
			displayName:  string
			description:  string
			grants:       #ShareGrants
			resourceType: "organization"
		}
		projects: [NAME=string]: {
			name:          NAME
			namespace:     "\(namespacePrefix)\(projectPrefix)\(NAME)"
			displayName:   string
			description:   string
			grants:        #ShareGrants
			defaultGrants: #ShareGrants
			resourceType:  "project"
			// organization is one of organizations.
			organization: or([for O, _ in organizations {O}])
		}

		// all are both, organizations first, and namespaces their
		// Namespaces, sorted.
		all: list.Concat([[for O in organizations {O}], [for P in projects {P}]])
		namespaces: list.SortStrings([for X in all {X.namespace}])

		// bindings are the RoleBindings of every grant of all, groups
		// first, each a #GitGrant's binding, which management-namespaces
		// renders in the kubernetes mode alone.
		bindings: [
			for X in all
			for KIND, GS in {Group: X.grants.roles, User: X.grants.users}
			for G in GS {
				(#GitGrant & {
					namespace:    X.namespace
					resourceType: X.resourceType
					kind:         KIND
					principal:    G.principal
					role:         G.role
				}).binding
			},
		]

		// The management organization: the SPA lists projects only within
		// the organization a person has chosen, so without one the
		// platform project is invisible. Platform owners own it, so they
		// see it in the organization list and may make projects in it;
		// access to a project's secrets is still the project's own grant.
		// It holds no Secrets: the server reads and writes Secrets only in
		// project namespaces.
		organizations: (platform.organization): {
			displayName: "Platform"
			description: "The platform's organization, holding its management project"
			grants: roles: [{principal: owners, role: "owner"}]
		}

		// The management project. Its grant: platform owners are owners of
		// the project, so they may list, create, update and delete its
		// secrets and change its grants. A project grant never cascades to
		// reading a secret's data, but an owner may share a secret to
		// themselves and then read it. Its default grant: platform owners
		// are owners of each secret made in it, so they may read it and
		// share it. The person who made a secret is always its owner too.
		projects: (platform.project): {
			organization: platform.organization
			displayName:  "Platform"
			description:  "Platform secrets, copied into the components that use them by External Secrets"
			grants: roles: [{principal: owners, role: "owner"}]
			defaultGrants: roles: [{principal: owners, role: "owner"}]
		}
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

		// controllerBindsConsole is whether the pinned release's controller
		// binds the console's rights on Secrets, secretsRole, in each
		// project Namespace, in every mode, as the --console-user it is
		// given: 0.23.0 and later.
		controllerBindsConsole: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 23

		// mode is the install's authorization mode, the cluster's pin
		// secretsManager.authorizationMode, annotations where it is unset:
		// the console's --authorization-mode and the mode marker on the
		// param, which move together. In annotations and shadow the share
		// annotations decide and the console calls the API as its own
		// ServiceAccount; in kubernetes the API server decides and the
		// console calls it as the person, through the authenticator's
		// Backend for it (PlatformAuthenticator.secretsManager).
		//
		// consoleRights is the mode whose rights the console's
		// ServiceAccount holds, the release's console overlay of that mode
		// (config/deploy/console/<mode>): the pin
		// secretsManager.consoleRights, the mode where it is unset, and
		// shadow while the mode is kubernetes only during a move between the
		// two (README.md, Secrets Manager RBAC, Moving the mode), which
		// pins.cue holds it to. It moves the console's RBAC alone, never the
		// flag or the marker. serviceAccountWrites is whether those are the
		// annotations and shadow overlays' rights, to read and write
		// Namespaces and Secrets, which the share annotations' handlers and
		// migrate --reverse call the API with.
		let P = Cluster.pins.secretsManager
		mode: [if P.authorizationMode != _|_ {P.authorizationMode}, "annotations"][0]
		consoleRights: [if P.consoleRights != _|_ {P.consoleRights}, mode][0]
		serviceAccountWrites: consoleRights != "kubernetes"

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
		// platform is the param's platformServiceAccounts and
		// platformNamespaces: Argo CD's application controller, which syncs
		// the organizations and projects git owns (git), and their
		// Namespaces. There, and nowhere else, the policies let it write the
		// share and default sharing annotations, create the Namespace with
		// no creator annotation, and set the owners, finalizers and
		// non-holos.run labels and annotations of the Namespace and the
		// owners and finalizers of its Secrets. Everyone who can act as it is
		// a grant authority over them: the application controller's pods,
		// whoever may impersonate it or mint its tokens, and every
		// AppProject that may sync a Namespace, which is the platform's
		// alone: a claim's AppProject syncs into the claim's namespace only,
		// and no cluster-scoped kind (components/project). holos-controller,
		// which writes Quay's robot tokens into the management project
		// (Promotion.tokens), is not one: it marks the Secrets it writes
		// with annotations and sets no owners or finalizers on them, which
		// the policies allow anyone, so naming it would only make it a
		// grant authority.
		platform: {
			serviceAccounts: [ArgoCD.applicationController.user]
			namespaces: Self.git.namespaces
		}

		console: user: "system:serviceaccount:\(Self.namespace):\(Self.name)"
		controller: {
			name: "\(Self.name)-controller"
			user: "system:serviceaccount:\(Self.namespace):\(name)"
			labels: "app.kubernetes.io/name": name
		}
	}
}

// #ShareGrants are the grants of one of the Secrets Manager's share
// annotations (SecretsManager.git): roles, a list for the -roles key, to
// groups by full path, and users, for the -users key, to people by email,
// each in the annotation's own JSON format.
#ShareGrants: {
	roles: [...#ShareGrant] | *[]
	users: [...#ShareGrant] | *[]
}

#ShareGrant: {
	principal: string
	role:      "viewer" | "editor" | "owner"
}

// #GitGrant is the RoleBinding of one grant git declares on an organization
// or project Namespace it owns (SecretsManager.git), for the kubernetes
// authorization mode, where the share annotations decide nothing and the API
// server decides by RBAC (holos-run/secrets-manager
// docs/authorization-modes.md, Platform ServiceAccounts). It binds the holos
// ClusterRole of the Namespace's type and the grant's role,
// holos-org-<role> or holos-project-<role>, to one subject: a group or a
// person as the authenticator names them (PlatformAuthenticator.#Group and
// #User), oidc: and the name, lowercased, which the policy
// holos-secrets-manager-rolebinding-subjects requires of every binding of a
// holos role.
//
// It carries neither the app.kubernetes.io/managed-by label nor
// holos.run/source, so the console shows it read-only and never deletes it,
// and the controller's migration never adopts it. Its name is
// platform-<type>-<role>-<kind>-<subject>-<hash>: the subject's name, as
// lowercase letters and digits, at most 40, and the first 8 hex digits of the
// SHA-256 of everything else it renders, as JSON, so two subjects whose names
// read alike, or one subject's grants in two Namespaces, never share a name or
// a file of the render. No name the console, the controller or the migration
// writes starts with platform-: theirs are migration-<role>-, scheduledgrant-
// and holos-secret-.
//
// Argo CD never changes one in place: the policy
// holos-secrets-manager-rolebinding-update lets no one but the console and
// the controller change a holos binding's subjects, labels or annotations,
// and roleRef never changes. So any change to what it renders, its role, its
// subject or a label or annotation added here, is another name, and Argo CD
// creates the new binding and prunes the old one. Not Replace=true, a PUT the
// policy refuses as it does an apply, nor Force=true with it, which deletes
// and creates the binding on every sync, with the grant gone in between. The
// one field Argo CD writes itself, its tracking annotation, is set when it
// creates the binding and stays while the Application keeps its name.
#GitGrant: {
	namespace:    string
	resourceType: "organization" | "project"
	kind:         "Group" | "User"
	principal:    string
	role:         "viewer" | "editor" | "owner"

	let Type = {organization: "org", project: "project"}[resourceType]
	let Subject = [
		if kind == "Group" {(PlatformAuthenticator.#Group & {claim: principal}).out},
		(PlatformAuthenticator.#User & {username: principal, email: principal}).out,
	][0]
	let Slug = strings.Trim(regexp.ReplaceAll("[^a-z0-9]+", strings.ToLower(principal), "-"), "-")
	let Short = [if len(Slug) > 40 {strings.TrimRight(strings.SliceRunes(Slug, 0, 40), "-")}, Slug][0]
	let Body = {
		metadata: "namespace": namespace
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "ClusterRole"
			name:     "holos-\(Type)-\(role)"
		}
		subjects: [{
			apiGroup: "rbac.authorization.k8s.io"
			"kind":   kind
			name:     Subject
		}]
	}
	let Hash = strings.SliceRunes(hex.Encode(sha256.Sum256(json.Marshal(Body))), 0, 8)

	binding: Body & {
		metadata: name: "platform-\(Type)-\(role)-\(strings.ToLower(kind))-\(Short)-\(Hash)"
	}
}
