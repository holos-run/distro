@extern(embed)
package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"list"
	"strings"
)

// keycloak-realm is the platform's realm, default, at issuer
// https://keycloak.treasury.bank.internal/realms/default, in two halves,
// because holos-controller 0.24.1, the platform controller, has no kind for
// a realm, a client scope or a protocol mapper, and no field for the device
// grant (interview Q50). holos-controller 0.26.0's Client has the device
// grant, a token lifespan and an audience mapper, for a client whose ID is
// a provider's login audience (#Platform.login, providers/apps); kubectl's
// client stays in the import:
//
//   - A KeycloakRealmImport creates the realm with what the controller cannot
//     reconcile: the groups client scope, the kubectl, argocd and
//     svc-seabank-controller clients, and svc-seabank-controller's admin
//     roles, which Keycloak's import format grants only through an entry for
//     the client's service-account user. It lists no other user: every person
//     and service user with a password is a User, below.
//     The Keycloak Operator imports it once, when the realm does not exist,
//     and never again: a change to it here reaches a running cluster only by
//     deleting the realm and the import (README.md, "The realm").
//   - the platform controller's resources, reconciled for as long as they
//     exist: the Instance every other resource names, the group
//     /platform/owners, the owners' membership in it, a User for each of the
//     site's owners (Keycloak.users) and for each person of the people
//     collection the cluster has by their own selector, and, on a cluster
//     that runs Quay (Quay.enabled), the service user svc-quay-controller's
//     User. Later items add their own Clients and Groups against the same
//     Instance, and each claim its members' Users (components/project).
//
// It also writes the credential the platform controller calls the admin API
// with, the PostSync Job that gives the Instance the private root (Q52), and
// the PostSync Job that puts the realm's user profile on a running realm
// (UserProfile), which locks each user's username and email.
//
// The secrets are generated here (#GeneratedSecret), in Keycloak's
// namespace, once per cluster, so none is in git and a rebuilt cluster has new
// ones:
//
//   - svc-seabank-controller, a login whose username is the client ID
//     and whose password is the client's secret, which reaches the import
//     through its placeholder, since the import's placeholders read Secrets
//     in the import's own namespace alone.
//   - seabank-user-<username>, the login of each person who signs in to the
//     realm with a password (Projects.accounts): the site's owners, the
//     people the cluster has and every member of every claim it takes. A
//     User here reads its own; a claim's User reads its member's through the
//     claim's ReferenceGrant in keycloak, which names the Secret
//     (components/project).
//   - svc-quay-controller, the Quay superuser's login, which
//     cmd/quay-bootstrap reads to mint the platform controller's Quay token,
//     where the cluster runs Quay.
//
// The controller reads its credential from its own namespace, so an
// ExternalSecret copies svc-seabank-controller there as
// seabank-controller-keycloak-creds, with the keys the controller reads,
// clientId and clientSecret, through a per-namespace store
// (#ScopedSecretStore), a SecretStore of External Secrets' kubernetes
// provider allowed to read that one Secret in keycloak and nothing else.
// The value is generated once, in one place, and the import and the
// controller read the same one; the copy follows the source within the hour
// should it ever be rotated, or at once with a forced refresh.
//
// Every resource here is in a namespace earlier components made, keycloak or
// seabank-controller, and every kind's CRD comes from an earlier
// component: KeycloakRealmImport from keycloak-operator, the
// keycloak.holos.run kinds from the platform controller, ExternalSecret and
// SecretStore from external-secrets.

let KC = Keycloak
let HC = PlatformController
let Namespace = KC.namespace

// Clients names the realm's client IDs (components/keycloak.cue).
let Clients = KC.clients

// ControllerSecret is the controller client's generated login,
// svc-seabank-controller.
let ControllerSecret = Clients.controller

// QuayUser is the service user Quay's SUPER_USERS names and
// cmd/quay-bootstrap logs in to Quay as (components/quay.cue, interview
// Q57a). It logs in through Quay's own Keycloak flow, with the realm's
// ordinary login form, so it is a user with a password rather than a
// client. Its first and last name are set, and the controller verifies its
// email, so Keycloak's VERIFY_PROFILE form never stands between the program
// and a session. Its Secret is named after it, which cmd/quay-bootstrap
// reads.
let QuayUser = Quay.controller

// RealmUsers are the people whose User is here, in the Instance's namespace,
// beside their Secret, by username (Projects.accounts): the site's owners
// (Keycloak.users) and the people of the collection the cluster has by their
// own selector (Projects.collected, which checks each). Every other member of
// a claim has their User in the claim's namespace (components/project).
let RealmUsers = {
	for U in KC.users {(U.username): Projects.accounts[U.username]}
	for P in Projects.collected {(P.username): Projects.accounts[P.username]}
}

// Owners is the group whose members are Argo CD admins (components/argocd),
// Keycloak.groups.owners, which the Substrate shim's policy reads too. The
// controller takes the path with or without its leading slash and creates
// the parent, platform, if it is missing; the claim carries the full path,
// /platform/owners. The Group is given it without the slash, as it always
// has been.
let Owners = {
	name: KC.groups.owners.name
	path: strings.TrimPrefix(KC.groups.owners.path, "/")
}

// BuiltinClientScopes are the client scopes Keycloak 26.8.2 creates in a new
// realm, as the admin API returns the master realm's on treasury, ids
// removed. A realm import that lists any client scope gets none of these:
// Keycloak creates its defaults only when the import's clientScopes is
// absent (RealmManager.importRealm), and the groups scope must be listed. So
// they are listed beside it, as a realm created without them would have them.
// A Keycloak upgrade that adds a default scope adds it to a realm already
// imported only if its migration says so, as 26.8.2's does for kc-admin-api.
_builtinClientScopes: _ @embed(file="client-scopes.json")
let BuiltinClientScopes = _builtinClientScopes

// UserProfile is the realm's user profile, Keycloak 26.8.2's default as the
// admin API returns it on every garage realm, with one change: a user may
// not edit their own username or email, only an administrator may. Group
// membership by email (GroupMembership, below, and every claim's) trusts the
// email, so a user who could set their own to an email a membership lists,
// such as a site owner's that no realm user holds yet, would be put in that
// group: in /platform/owners, cluster admin, Argo CD admin and a Quay
// superuser. Keycloak applies the permissions everywhere a user edits their
// profile, the account console and its REST API and the update-profile form
// alike. editUsernameAllowed, false by default, already makes the username
// read-only; the profile says so as well. Attributes the profile does not
// declare stay off (no unmanagedAttributePolicy), so a user cannot set one,
// such as the controller's holos.run/owner-uid either.
//
// The import gives a new realm the profile, and the PostSync Job
// realm-user-profile puts it on a running one at every sync, since the
// import is one-shot. Edit the file to change the profile: a change made in
// the admin console lasts until the next sync.
_userProfile: _ @embed(file="user-profile.json")
let UserProfile = json.Marshal(_userProfile)

// UserProfileJob is the PostSync Job that puts UserProfile on the realm, its
// ConfigMap the file it sends.
let UserProfileJob = "realm-user-profile"

// The realm's default client scopes, which every client in the realm,
// including the ones the platform controller creates later, gets unless it names its
// own: Keycloak's defaults, as for master, and groups as a default default
// scope, so every token carries the groups claim without a mapper of its own.
let DefaultScopes = ["role_list", "saml_organization", "AuthnContextClassRef", "profile", "email", "roles", "web-origins", "acr", "basic", "groups"]
let OptionalScopes = ["offline_access", "address", "phone", "microprofile-jwt", "organization"]

// AdminAPIScope is the built-in client scope a token needs to reach the Admin
// REST API since Keycloak 26.8.2 (CVE-2026-19688): it adds the realm's admin
// URL to the token's aud and itself to its scope, and the API answers 401
// without both. It is in no realm default, so no other client's tokens carry
// that audience. Keycloak gives it to admin-cli and security-admin-console
// alone, so the platform controller's client names it here.
let AdminAPIScope = "kc-admin-api"

// ControllerMapperTypes are the protocol mappers a client administrator may
// write without manage-realm. Since 26.8.2 the list is empty unless a realm
// sets it, and the controller makes one mapper of this type on every Client
// it reconciles, before it delivers the client's secret, so without it a new
// Client never gets Ready. The controller now holds manage-realm, below, which
// writes any mapper; the attribute stays, so a realm imported before the role
// was added, and any other client administrator, keep to this one type.
let ControllerMapperTypes = "oidc-usermodel-client-role-mapper"

// Placeholders are the import's environment variables, which the operator
// sets on its import Job from the Secrets named, and which Keycloak puts in
// place of ${NAME} in the realm as it imports it. The values are never in
// the resource or in git. The one left is the controller client's secret,
// which the controller cannot set itself, since it calls the admin API with
// it; every user's password is its User's (passwordSecretRef). An environment
// variable's name cannot carry a dash, which a brand's slug may have, so the
// controller client's is brand-neutral.
let Placeholders = {
	SVC_CONTROLLER_CLIENT_SECRET: secret: {name: ControllerSecret, key: "password"}
}

// ArgoCDURL is Argo CD's URL, the base of its redirects.
let ArgoCDURL = "https://\(IngressGateway.hosts.argocd)"

// CABundle is the PostSync Job that writes the private root into the
// Instance's caBundle, its ServiceAccount and Role.
let CABundle = "instance-cabundle"

// KubectlImage is alpine/kubectl, which has a shell for the Job's script, pinned
// by index digest (Cluster.pins.kubectl).
let KubectlImage = "docker.io/alpine/kubectl:\(Cluster.pins.kubectl.version)@\(Cluster.pins.kubectl.digest)"

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// The realm (Q50). The operator runs a Job from the server's image
		// that imports it straight into the database, with
		// override=false: an existing realm is left as it is, so this
		// imports once. Its status reports Done; a failed import's Job
		// stays for its logs.
		KeycloakRealmImport: (KC.realm): {
			metadata: namespace: Namespace
			spec: {
				keycloakCRName: KC.name
				placeholders:   Placeholders
				realm: {
					realm:       KC.realm
					displayName: Brand.name
					enabled:     true
					// TLS ends at the gateway, which sets
					// X-Forwarded-Proto, so every request arrives as
					// https. Logins are by email or username; nobody
					// registers themselves.
					sslRequired:            "external"
					registrationAllowed:    false
					loginWithEmailAllowed:  true
					duplicateEmailsAllowed: false

					clientScopes: list.Concat([BuiltinClientScopes, [{
						// The groups scope (Q6): each user's groups, by
						// full path, in the ID token, the access token
						// and userinfo, under the claim groups. A realm
						// default default scope, so it is in every
						// client's tokens, the controller's clients
						// included, and a client may ask for it by name,
						// as Argo CD does.
						name:        KC.groupsClaim
						description: "Group membership, by full path"
						protocol:    "openid-connect"
						attributes: {
							"include.in.token.scope":    "true"
							"display.on.consent.screen": "false"
						}
						protocolMappers: [{
							name:            KC.groupsClaim
							protocol:        "openid-connect"
							protocolMapper:  "oidc-group-membership-mapper"
							consentRequired: false
							config: {
								"claim.name":                KC.groupsClaim
								"full.path":                 "true"
								"id.token.claim":            "true"
								"access.token.claim":        "true"
								"userinfo.token.claim":      "true"
								"introspection.token.claim": "true"
							}
						}]
					}]])
					defaultDefaultClientScopes:  DefaultScopes
					defaultOptionalClientScopes: OptionalScopes
					attributes: allowedProtocolMapperTypesForClientAdministrators: ControllerMapperTypes

					// The user profile, as a realm export holds it:
					// its JSON in the declarative provider's config.
					components: "org.keycloak.userprofile.UserProfileProvider": [{
						providerId: "declarative-user-profile"
						subComponents: {}
						config: "kc.user.profile.config": [UserProfile]
					}]

					// Fine-grained admin permissions, version 2, which
					// Keycloak 26.8.2 enables by default as a server
					// feature and a realm turns on here. Turning it on
					// makes the system client admin-permissions, whose
					// authorization policies a Group's custodians are
					// written as (holos-run/controller #54): members of
					// a custodian group may open the groups that name
					// them, add and remove users, and list users, and
					// nothing else. A custodian reaches those groups
					// by ID or path; search and list answer 403
					// (README.md, "Custodians"). It grants nobody
					// anything by itself. A realm imported without
					// it gets it by hand, once (README.md, "The
					// realm").
					adminPermissionsEnabled: true

					clients: [
						{
							// kubectl: a person's login for the
							// cluster, through the device grant, or
							// kubelogin's authorization code with PKCE
							// on a loopback listener (RFC 8252), which
							// it defaults to ports 8000 and 18000 for;
							// both loopback spellings, since which one
							// the browser returns depends on how the
							// host resolves localhost. Public, so no
							// secret, no client credentials, no
							// password grant. Its client ID is the
							// audience the Substrate shim pins: the ID
							// token's aud.
							//
							// PKCE is not required here, unlike argocd.
							// Keycloak 26.8.1 applies a client's
							// pkce.code.challenge.method to the device
							// grant too, and refuses a device
							// authorization request without a
							// code_challenge, which RFC 8628 clients
							// such as kubelogin's device-code mode do
							// not all send. kubelogin's authorization
							// code flow sends PKCE on its own when the
							// issuer advertises S256, as this one does.
							clientId:                  Clients.kubectl
							name:                      "kubectl"
							enabled:                   true
							protocol:                  "openid-connect"
							publicClient:              true
							standardFlowEnabled:       true
							implicitFlowEnabled:       false
							directAccessGrantsEnabled: false
							serviceAccountsEnabled:    false
							redirectUris: [
								"http://localhost:8000",
								"http://localhost:18000",
								"http://127.0.0.1:8000",
								"http://127.0.0.1:18000",
							]
							attributes: "oauth2.device.authorization.grant.enabled": "true"
						},
						{
							// argocd: Argo CD's UI and CLI, a public
							// client with PKCE, S256 (Q51): neither can
							// keep a secret. The UI's redirect is
							// /pkce/verify, where its browser code
							// finishes the exchange, and
							// /auth/callback the server's; the CLI's
							// `argocd login --sso` listens on
							// localhost:8085. The UI calls the token
							// endpoint from the browser, so its origin
							// is allowed.
							clientId:                  Clients.argocd
							name:                      "Argo CD"
							enabled:                   true
							protocol:                  "openid-connect"
							publicClient:              true
							standardFlowEnabled:       true
							implicitFlowEnabled:       false
							directAccessGrantsEnabled: false
							serviceAccountsEnabled:    false
							rootUrl:                   ArgoCDURL
							baseUrl:                   "/applications"
							redirectUris: [
								"\(ArgoCDURL)/auth/callback",
								"\(ArgoCDURL)/pkce/verify",
								"http://localhost:8085/auth/callback",
							]
							webOrigins: [ArgoCDURL]
							attributes: {
								"pkce.code.challenge.method": "S256"
								"post.logout.redirect.uris":  "\(ArgoCDURL)/applications"
							}
						},
						{
							// svc-seabank-controller: the
							// platform controller's own login, client credentials alone. Its
							// secret is the generated one, through
							// the placeholder.
							clientId:                  Clients.controller
							name:                      PlatformController.name
							enabled:                   true
							protocol:                  "openid-connect"
							publicClient:              false
							clientAuthenticatorType:   "client-secret"
							secret:                    "${SVC_CONTROLLER_CLIENT_SECRET}"
							standardFlowEnabled:       false
							implicitFlowEnabled:       false
							directAccessGrantsEnabled: false
							serviceAccountsEnabled:    true
							defaultClientScopes: list.Concat([DefaultScopes, [AdminAPIScope]])
						},
					]

					// The client's service-account user, the one user
					// the import lists, since Keycloak's import format
					// grants a client's service account its roles
					// nowhere else and the controller has no kind for
					// them. It has no password: Keycloak makes it with the
					// client, and nobody signs in as it.
					users: [
						{
							// svc-seabank-controller's service account
							// user, with the realm-management roles
							// the controller's kinds need: clients
							// (manage-clients, query-clients),
							// groups, users and memberships
							// (manage-users, query-groups), and
							// manage-realm for a Group's
							// custodians, whose policies and
							// permissions it writes on the
							// admin-permissions client
							// (adminPermissionsEnabled, above),
							// which Keycloak lets only manage-realm
							// write. manage-realm administers the
							// realm's settings too: flows, keys,
							// user federation, realm roles and the
							// admin permissions themselves
							// (README.md, "The realm", says what it
							// widens and what still limits it). It
							// amounts to realm-admin of this realm:
							// partialImport, which checks only
							// manage-realm, can give a user any role
							// here. It is still the narrowest that
							// works, since the admin-permissions
							// client's authorization endpoints take
							// nothing less; what limits it is the
							// realm boundary and who can read its
							// Secret.
							username:               "service-account-\(Clients.controller)"
							enabled:                true
							serviceAccountClientId: Clients.controller
							clientRoles: "realm-management": [
								"manage-clients",
								"manage-realm",
								"manage-users",
								"query-clients",
								"query-groups",
							]
						},
					]
				}
			}
		}

		// The Instance every keycloak.holos.run resource names: the realm
		// at Keycloak's public URL, through the gateway, whose
		// certificate is the private CA's. Its caBundle is the private
		// root, which the PostSync Job below writes, since the root is
		// minted in the cluster and is not in git (Q52); Argo CD ignores
		// the field (registry.cue). Until the Job has run, the Instance
		// reports a TLS error. The credential Secret is resolved in the
		// controller's own namespace, whatever the Instance's.
		Instance: (HC.instance.name): {
			metadata: namespace: HC.instance.namespace
			spec: {
				url:   KC.url
				realm: KC.realm
				credentialsSecretRef: name: HC.credentials
			}
		}

		// /platform/owners, whose members are Argo CD admins. In the
		// Instance's namespace, so no ReferenceGrant: a reference within
		// a namespace needs none.
		Group: (Owners.name): {
			metadata: namespace: HC.instance.namespace
			spec: {
				path: Owners.path
				instanceRef: name: HC.instance.name
			}
		}

		// The site's owners in /platform/owners. The controller finds a
		// member by email among the realm's users, which their Users, below,
		// make.
		GroupMembership: (Owners.name): {
			metadata: namespace: HC.instance.namespace
			spec: {
				instanceRef: name: HC.instance.name
				groupRef: name:    Owners.name
				members: [for U in KC.users {email: U.email}]
			}
		}

		// Each of the site's owners and each person of the people collection
		// this cluster has by their own selector (RealmUsers), and nothing
		// else of a person's: no group, and no place on holos-authenticator's
		// allowlist, but an owner's membership above. Here, not in a component
		// of its own, which would add an Application and move every later sync
		// wave. In the Instance's namespace, beside the Secret, so no
		// ReferenceGrant, as for the Group above. A claim that names one of
		// them renders no User, so this is the one resource for them, however
		// many claims do. adopt, because the realm may have them already, from
		// an import that listed them or a claim's User before them, and
		// Orphan, because a person is not the platform's to delete: removing
		// them leaves the user and their password. The name is theirs, so
		// Keycloak's profile form never stops a first login. The password is
		// the generated one, which the controller sets when the user is made,
		// adopted or the Secret changes, so each rebuild sets a new one, and a
		// password the person changes in Keycloak lasts until then, or until
		// another User adopts them. A person who names an upstream identity
		// provider has no password and is linked to the provider instead
		// (Projects.accounts). One who switches to a provider keeps the
		// password they had in Keycloak, and their Secret stays, since neither
		// the User nor Argo CD removes them: both are removed by hand
		// (README.md, People).
		for A in RealmUsers {
			User: (A.username): {
				metadata: namespace: HC.instance.namespace
				spec: {
					email:     A.email
					username:  A.username
					firstName: A.firstName
					lastName:  A.lastName
					instanceRef: name: HC.instance.name
					if A.secret != _|_ {passwordSecretRef: name: A.secret}
					if A.identityProvider != _|_ {identityProviderLink: A.identityProvider}
					adopt:          true
					deletionPolicy: "Orphan"
				}
			}
		}

		// The Quay superuser, svc-quay-controller, with its generated
		// password, on a cluster that runs Quay. adopt, because a realm
		// imported before this User existed has it from the import or from the
		// hand step that once made it (README.md, Quay), and Orphan, so a
		// cluster that stops running Quay keeps the user until someone removes
		// it. The controller's user gets the realm's default role, as a person
		// does, and no group: Quay makes it a superuser by name.
		if Quay.enabled {
			User: (QuayUser.username): {
				metadata: namespace: HC.instance.namespace
				spec: {
					email:     QuayUser.email
					username:  QuayUser.username
					firstName: QuayUser.firstName
					lastName:  QuayUser.lastName
					instanceRef: name:       HC.instance.name
					passwordSecretRef: name: QuayUser.username
					adopt:          true
					deletionPolicy: "Orphan"
				}
			}
		}

		// seabank-controller-keycloak-creds, the keys the controller
		// reads from svc-seabank-controller's username and password. Not
		// immutable, unlike its source: it is a copy, and follows the
		// source.
		ExternalSecret: (HC.credentials): {
			metadata: namespace: HC.namespace
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: "keycloak"}
				target: {
					name:           HC.credentials
					creationPolicy: "Owner"
					template: {
						engineVersion: "v2"
						mergePolicy:   "Replace"
						data: {
							clientId:     "{{ .username }}"
							clientSecret: "{{ .password }}"
						}
					}
				}
				dataFrom: [{extract: key: ControllerSecret}]
			}
		}

		// realm-user-profile puts UserProfile, above, on the realm, which
		// the import gave only a realm it created. It runs after every sync,
		// as instance-cabundle does, so a profile changed by hand goes back
		// at the next sync. It calls the admin API with the platform
		// controller's login, svc-seabank-controller, whose manage-realm
		// writes the profile, through the gateway that the Instance names,
		// trusting the private root. A new realm may still be importing when
		// the Job first runs, so it tries for four minutes before it fails.
		// It needs nothing of the Kubernetes API, so it has no token.
		ConfigMap: (UserProfileJob): {
			metadata: namespace:       Namespace
			data: "user-profile.json": UserProfile
			// The Job is a hook, which a change to its script alone does not
			// run: Argo CD leaves a hook out of an Application's sync status.
			// The digest makes each change of PublicRealmScript, turning it on
			// first, a change to sync, and so runs it.
			if PublicNames.enabled {
				metadata: annotations: "holos.run/public-realm-script": hex.Encode(sha256.Sum256(PublicRealmScript))
			}
		}
		Job: (UserProfileJob): {
			metadata: {
				namespace: Namespace
				annotations: {
					"argocd.argoproj.io/hook":               "PostSync"
					"argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation,HookSucceeded"
				}
			}
			spec: {
				backoffLimit:          2
				activeDeadlineSeconds: 300
				template: spec: {
					restartPolicy:                "OnFailure"
					automountServiceAccountToken: false
					securityContext: {
						runAsNonRoot: true
						runAsUser:    65534
						runAsGroup:   65534
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						name:  "put"
						image: KubectlImage
						command: ["/bin/sh", "-c", UserProfileScript]
						env: [{name: "HOME", value: "/tmp"}]
						volumeMounts: [
							{name: "login", mountPath: "/login", readOnly: true},
							{name: "profile", mountPath: "/profile", readOnly: true},
							{name: "private-ca", mountPath: "/private-ca", readOnly: true},
							{name: "tmp", mountPath: "/tmp"},
						]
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
					volumes: [
						{name: "login", secret: secretName: ControllerSecret},
						{name: "profile", configMap: name: UserProfileJob},
						{name: "private-ca", configMap: name: PrivateCA.bundle},
						{name: "tmp", emptyDir: {}},
					]
				}
			}
		}

		// instance-cabundle writes the private root, from trust-manager's
		// private-ca ConfigMap in this namespace, into the Instance's
		// caBundle (Q52), base64 as the field's format: byte asks. It
		// runs after every sync, as an Argo CD PostSync hook, deleted and
		// re-created each time (BeforeHookCreation), and deleted once it
		// succeeds (HookSucceeded); a failed one stays for its logs. The
		// patch is a merge patch under its own field manager, which Argo
		// CD's server-side apply, not owning the field, leaves alone.
		ServiceAccount: (CABundle): metadata: namespace: Namespace
		Role: (CABundle): {
			metadata: namespace: Namespace
			rules: [{
				apiGroups: ["keycloak.holos.run"]
				resources: ["instances"]
				resourceNames: [HC.instance.name]
				verbs: ["get", "patch"]
			}]
		}
		RoleBinding: (CABundle): {
			metadata: namespace: Namespace
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     CABundle
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      CABundle
				namespace: Namespace
			}]
		}
		Job: (CABundle): {
			metadata: {
				namespace: Namespace
				annotations: {
					"argocd.argoproj.io/hook":               "PostSync"
					"argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation,HookSucceeded"
				}
			}
			spec: {
				backoffLimit:          6
				activeDeadlineSeconds: 300
				template: spec: {
					restartPolicy:      "OnFailure"
					serviceAccountName: CABundle
					securityContext: {
						runAsNonRoot: true
						runAsUser:    65534
						runAsGroup:   65534
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						name:  "patch"
						image: KubectlImage
						command: ["/bin/sh", "-c", CABundleScript]
						env: [{name: "HOME", value: "/tmp"}]
						volumeMounts: [
							{name: "private-ca", mountPath: "/private-ca", readOnly: true},
							{name: "tmp", mountPath: "/tmp"},
						]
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
					volumes: [
						{name: "private-ca", configMap: name: PrivateCA.bundle},
						{name: "tmp", emptyDir: {}},
					]
				}
			}
		}
	}

	// The copy of svc-seabank-controller into the controller's namespace,
	// through a per-namespace store (#ScopedSecretStore) whose
	// ServiceAccount, keycloak-secret-reader, may get that one Secret in
	// keycloak. The reader keeps the name it had before the definition
	// existed, rather than the default, seabank-controller-keycloak-reader,
	// so the render and the cluster do not change.
	resources: (#ScopedSecretStore & {
		name:      "keycloak"
		namespace: HC.namespace
		source:    Namespace
		secrets: [ControllerSecret]
		reader: "keycloak-secret-reader"
	}).resources

	resources: (#GeneratedSecret & {
		name:      ControllerSecret
		namespace: Namespace
		username:  Clients.controller
	}).resources

	// One login per person who signs in with a password, on this cluster,
	// whichever User reads it: theirs here, or a claim's (Projects.accounts).
	// A person leaves the cluster with their last claim, and Prune=false
	// leaves their login behind on purpose, so ignoreExtraneous keeps
	// keycloak-realm Synced without it, and the root's sync, which waits on
	// keycloak-realm's wave, goes on to prune the claim's Application.
	for A in Projects.accounts if A.secret != _|_ {
		resources: (#GeneratedSecret & {
			name:             A.secret
			namespace:        Namespace
			username:         A.username
			ignoreExtraneous: true
		}).resources
	}

	if Quay.enabled {
		resources: (#GeneratedSecret & {
			name:      QuayUser.username
			namespace: Namespace
			username:  QuayUser.username
		}).resources
	}
}).tasks

// CABundleScript patches the Instance's caBundle with the private root, the
// PEM base64-encoded on one line.
let CABundleScript = strings.Join([
	"set -eu",
	"ca=$(base64 < /private-ca/\(PrivateCA.bundleKey) | tr -d '\\n')",
	"kubectl -n \(HC.instance.namespace) patch instances.keycloak.holos.run \(HC.instance.name) --type=merge --field-manager=\(CABundle) -p \"{\\\"spec\\\":{\\\"caBundle\\\":\\\"$ca\\\"}}\"",
], "\n")

// UserProfileScript fetches a token for svc-seabank-controller by its client
// credentials, from the files of its Secret, and puts the profile on the
// realm with it.
//
// Every curl pins Keycloak's host to the address the pod's resolver gives,
// with --resolve, and still verifies the certificate for the name. curl sends
// any name under .localhost to the loopback without asking DNS, so on
// tidepool, whose names are under tidepool.localhost, a plain curl would
// reach the pod itself (README.md, Names and trust on tidepool); getent asks
// CoreDNS, as the controller's Go client does.
//
// The token goes from the response to a header file in the Job's own
// emptyDir, never to argv or the log, and both files are removed once used.
// A failed call logs Keycloak's status and response body, with any token in
// it removed, since curl can fail after a body that carries one.
let UserProfileScript = #"""
	set -eu
	umask 077
	ca=/private-ca/\#(PrivateCA.bundleKey)
	host=\#(KeycloakHost)
	base=https://$host
	n=0
	while :; do
	  ip=$(getent hosts "$host" | awk '{print $1; exit}') || ip=
	  if [ -n "$ip" ]; then
	    case $ip in *:*) ip="[$ip]" ;; esac
	    code=$(curl -sS --cacert "$ca" --resolve "$host:443:$ip" -o /tmp/token.json -w '%{http_code}' --data-urlencode grant_type=client_credentials --data-urlencode client_id@/login/username --data-urlencode client_secret@/login/password "$base/realms/\#(KC.realm)/protocol/openid-connect/token") || code=000
	    [ "$code" = 200 ] && break
	    echo "token: HTTP $code: $(head -c 1000 /tmp/token.json 2>/dev/null | sed 's/"[a-z_]*token" *: *"[^"]*"/"<token removed>"/g')" >&2
	  else
	    echo "token: cannot resolve $host" >&2
	  fi
	  n=$((n+1))
	  [ "$n" -lt 24 ] || { echo 'no token for the realm after four minutes' >&2; exit 1; }
	  sleep 10
	done
	sed -n 's/.*"access_token" *: *"\([^"]*\)".*/Authorization: Bearer \1/p' /tmp/token.json > /tmp/auth
	rm -f /tmp/token.json
	[ -s /tmp/auth ] || { echo 'token: no access_token in the response' >&2; exit 1; }\#(PublicRealmScript)
	code=$(curl -sS --cacert "$ca" --resolve "$host:443:$ip" -X PUT -H @/tmp/auth -H 'Content-Type: application/json' --data-binary @/profile/user-profile.json -o /tmp/out -w '%{http_code}' "$base/admin/realms/\#(KC.realm)/users/profile") || code=000
	rm -f /tmp/auth
	case $code in
	2??) echo 'user profile put on realm \#(KC.realm)' ;;
	*) echo "users/profile: HTTP $code: $(head -c 1000 /tmp/out 2>/dev/null)" >&2; exit 1 ;;
	esac
	"""#

// PublicRealmScript closes, before the token endpoint is reachable from
// outside the private network (PublicNames), the two ways it would take a
// guessed password: it turns on the realm's lockout after repeated failures,
// and takes the password grant from the built-in client admin-cli, which
// Keycloak gives it in every realm. It is part of the user profile's Job, so
// it holds again at every sync, and it fails the sync where it cannot. On a
// cluster without public names it has only OfflineScopeScript. It writes only
// the fields it names: Keycloak leaves out of an update what the request does
// not have.
let PublicRealmScript = [
	if PublicNames.enabled {
		#"""

		api() { curl -sS --cacert "$ca" --resolve "$host:443:$ip" -H @/tmp/auth -H 'Content-Type: application/json' "$@"; }
		code=$(api -X PUT -d '{"bruteForceProtected":true}' -o /tmp/out -w '%{http_code}' "$base/admin/realms/\#(KC.realm)") || code=000
		case $code in 2??) ;; *) echo "realm: HTTP $code: $(head -c 1000 /tmp/out 2>/dev/null)" >&2; exit 1 ;; esac
		id=$(api -f "$base/admin/realms/\#(KC.realm)/clients?clientId=admin-cli" | sed -n 's/^\[{"id" *: *"\([0-9a-f-]*\)".*/\1/p')
		[ -n "$id" ] || { echo 'admin-cli: not found in the realm' >&2; exit 1; }
		code=$(api -X PUT -d '{"clientId":"admin-cli","directAccessGrantsEnabled":false}' -o /tmp/out -w '%{http_code}' "$base/admin/realms/\#(KC.realm)/clients/$id") || code=000
		case $code in 2??) echo 'lockout on, and no password grant for admin-cli' ;; *) echo "admin-cli: HTTP $code: $(head -c 1000 /tmp/out 2>/dev/null)" >&2; exit 1 ;; esac
		\#(OfflineScopeScript)
		"""#
	},
	#"""

	api() { curl -sS --cacert "$ca" --resolve "$host:443:$ip" -H @/tmp/auth -H 'Content-Type: application/json' "$@"; }
	\#(OfflineScopeScript)
	"""#,
][0]

// OfflineScopeScript gives the client scope offline_access the realm role of
// its name, as Keycloak does in a realm it makes itself and the import does
// not. It runs on every cluster, with or without public names. A Claude
// connector asks for the scope because the issuer's metadata lists it, and a
// client without fullScopeAllowed, as the MCP client is, gets the role only
// through the scope. Without it the token endpoint refuses the whole sign-in:
// "Offline tokens not allowed for the user or client".
let OfflineScopeScript = #"""
	id=$(api -f "$base/admin/realms/\#(KC.realm)/client-scopes" | sed -n 's/.*{"id" *: *"\([0-9a-f-]*\)", *"name" *: *"offline_access".*/\1/p')
	[ -n "$id" ] || { echo 'offline_access: no such client scope in the realm' >&2; exit 1; }
	role=$(api -f "$base/admin/realms/\#(KC.realm)/roles/offline_access") || { echo 'offline_access: no such role in the realm' >&2; exit 1; }
	code=$(api -X POST -d "[$role]" -o /tmp/out -w '%{http_code}' "$base/admin/realms/\#(KC.realm)/client-scopes/$id/scope-mappings/realm") || code=000
	case $code in 2??) echo 'offline_access gives its role' ;; *) echo "offline_access: HTTP $code: $(head -c 1000 /tmp/out 2>/dev/null)" >&2; exit 1 ;; esac
	"""#

// KeycloakHost is Keycloak's host name, the Instance's URL without its scheme.
let KeycloakHost = strings.TrimPrefix(KC.url, "https://")
