package holos

// secrets-manager is the Bank of the Salish Sea Secrets Manager (interview
// Q18, SecretsManager.appName), at
// https://secrets.treasury.bank.internal: a Go server with a web UI that
// manages Kubernetes Secrets directly, with Keycloak login and project
// grants, so there is no external store. A platform secret is made here, in
// the management namespace seabank-prj-platform (Q54), which
// management-namespaces renders, early in the registry, and copied into each
// consumer's namespace by an ExternalSecret through that consumer's
// per-namespace store (#ScopedSecretStore).
//
// SecretsManager (components/secrets-manager.cue) holds the release, the
// names and the URL. The server is one Deployment of the release's
// distroless image, serving plain HTTP on 8080 behind the ingress gateway,
// which terminates TLS as it does for Keycloak, in the mesh namespace
// secrets-manager. It keeps no state of its own beyond Namespaces and
// Secrets: a project is a Namespace named seabank-prj-<project> with its
// labels, and every grant is a JSON annotation on a Namespace or a Secret.
//
// Login is OIDC against the realm default, through the public client
// secrets-manager, which a platform controller Client here creates. The SPA
// runs the authorization code flow with PKCE in the browser and sends a
// token as its bearer to the server's API, which verifies it as an ID token:
// iss the realm's issuer, aud the client ID, and the person's groups from
// the claim groups. The platform's services authenticate a person with the ID token,
// never the access token (Q53, ADR 0002).
//
// Platform owners alone create organizations (Q55), and own the platform
// organization and project. A project grant never cascades to reading a
// secret's data: reading needs a grant on the secret itself, which the
// platform project's default grant (components/management-namespaces) puts
// on every new secret for platform owners. A project owner may still share a
// secret to themselves, and so read it.
//
// Every kind's CRD comes from an earlier component: Client and the
// security.holos.run ReferenceGrant from the platform controller, HTTPRoute from
// gateway-api. The Instance the Client names is keycloak-realm's.

let SM = SecretsManager
let NS = SM.namespace
let Name = SM.name
let Labels = SM.labels

// The vendored release (vendor/<version>), for each version a cluster pins
// from 0.22.0 (SecretsManager.rbac): the kustomize bases of
// holos-run/secrets-manager, unmodified, each base's resource files without
// its kustomization.yaml. config/crd/bases as crd/, config/rbac as rbac/, and
// config/policy as policy/, without params.yaml, the base's example param,
// which this component writes from SecretsManager.rbac.param. config/deploy
// and config/monitoring are not vendored: the controller's Deployment and
// RBAC are written here, as the console's are, so they carry the
// distribution's names and the mesh's needs, and the platform has no
// Prometheus Operator.
//
// 0.22.0's, from commit e8bd9b1, vendored before the tag is pushed and as
// the release ships it:
//
//	crd/secrets.holos.run_scheduledgrants.yaml   sha256:e6aa2a4daf527ee923b1cbe77227908512864ddc80d9caab5c8db39410dafcf9
//	rbac/creator_roles.yaml                      sha256:f3d6780121aed15b8bbdf82be68aea51586b9999d1f3163e8dd0c9debd2c65ff
//	rbac/organization_roles.yaml                 sha256:9ddd952e5c66fc5a61ff59f01cd98931aebf67ec9bd2635b5a0c6f368a7379e1
//	rbac/project_roles.yaml                      sha256:571f75b192e0e80f7c82cbfdb909c22d58e186e1117c4e42dcf2ab1d5306b7cb
//	policy/controller_rbac.yaml                  sha256:455cad91fcf7f6335fdd1abf3d554526b3934da90484fc47ce4c4007c5a68dfe
//	policy/namespace_create.yaml                 sha256:4de5aca5127a9b7b4eb8fc6421ab9a34a5a8ade896b6e7b18143be8e46f7f97c
//	policy/namespace_unmanaged.yaml              sha256:eff4dc96080454ae1d395974981edd57f58ecb4e40d824163fefed85c0849fe3
//	policy/namespace_update.yaml                 sha256:224b882f82fd882f48bb769070bbb5c6c1889212a930153948c2d9a44686c100
//	policy/param_guard.yaml                      sha256:ce44836be7e3238bf012e65b4f4593c5c211134cf9a9afc32efcd5394044452d
//	policy/rolebinding_provenance.yaml           sha256:a06a984bfdd2a85d5559a83884c58d8e70d40a2720382e0ce8c4a8065e0fc5bb
//	policy/rolebinding_subjects.yaml             sha256:373fdb388c8db3e019c79bdb4107304bdc0257fbdd0b988200134f0a7d290667
//	policy/rolebinding_update.yaml               sha256:127e7d4ed26e45d96f8a400443121d8b968fadef9d9a2fd005259b3f80805b19
//	policy/scheduledgrant.yaml                   sha256:454edb766df3a2892f2dc6f6cce77485632f130ca4fb992aa72354fd2170213c
//	policy/secret.yaml                           sha256:ac92453ed05fd3fe5a6dda37ebdb8aa6e25f9bb54072c41cfc5282d2964c9f09
//	policy/secret_delete.yaml                    sha256:5e19d7518b7003dd3e578b2f872daaccf65a6e1b17606924606d62db7f97a0f1

// CAMount is where trust-manager's private-ca ConfigMap is mounted, and
// CACert the private root's path in it. The server adds the root to the
// system pool for its calls to the issuer, discovery and JWKS, through the
// gateway, whose certificate the private CA issues.
let CAMount = "/etc/ssl/private-ca"
let CACert = "\(CAMount)/\(PrivateCA.bundleKey)"

holos: spec: artifacts: [(#ResourcesArtifact & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (NS): metadata: labels: Istio.ambient & IngressGateway.routes

		// The server acts as its own ServiceAccount and impersonates no
		// one. It reads and writes Secrets only in project namespaces,
		// seabank-prj-<project>, and in this distro those come from git, as
		// organizations come only from platform owners (Q55). So its access
		// is two ClusterRoles:
		//
		//   - Name, bound cluster wide: namespaces, to list, read, make,
		//     update and delete organizations and projects, which are
		//     Namespaces the server may make at runtime.
		//   - SM.secretsRole, secrets, bound by a RoleBinding in each
		//     project namespace git renders, beside the namespace
		//     (components/management-namespaces), so seabank-prj-platform
		//     alone for now.
		//
		// The cost: a project made in the UI has a namespace but no access
		// to its secrets, and the UI fails on them, until git adds its
		// RoleBinding. A ProjectClaim renders no Secrets Manager project yet
		// (interview Q64); rendering one, with its RoleBinding, for each
		// claim is the tech debt item
		// secrets-manager-project-for-each-projectclaim. The
		// namespace writes are still cluster wide: the ServiceAccount may
		// update or delete any Namespace in the cluster, and deleting one
		// deletes everything in it, Keycloak's included. A
		// ValidatingAdmissionPolicy holding its namespace writes to
		// SM.namespacePrefix namespaces with the server's labels is open
		// hardening.
		ServiceAccount: (Name): metadata: namespace: NS
		ClusterRole: (Name): rules: [{
			apiGroups: [""]
			resources: ["namespaces"]
			verbs: ["get", "list", "create", "update", "delete"]
		}]
		ClusterRole: (SM.secretsRole): rules: [{
			apiGroups: [""]
			resources: ["secrets"]
			verbs: ["get", "list", "create", "update", "delete"]
		}]
		ClusterRoleBinding: (Name): {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     Name
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      Name
				namespace: NS
			}]
		}

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica: the server is stateless, and one is the
				// base's size.
				replicas: 1
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName: Name
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: SM.image
							args:  Args
							ports: [{name: "http", containerPort: SM.port}]
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits. /readyz answers once the server has
							// read its configuration and is about to listen.
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/readyz"
								port: "http"
							}
							volumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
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
						// Not optional, unlike Argo CD's: trust-manager
						// comes earlier in the registry, and without the
						// root the server cannot reach the issuer, so the
						// pod waits for it.
						volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "http", port: SM.port, targetPort: "http"}]
			}
		}

		// The server serves /metrics, Prometheus's, unauthenticated, on the
		// same port as the UI and the API, so the route does not forward
		// it. Of a request's rules the one with the longest matching path
		// prefix wins, so /metrics and everything under it meets the first
		// rule, which has no backend: the Gateway API answers such a rule
		// with a 500, and the request never reaches the server. Everything
		// else meets the second. The gateway normalizes the path before it
		// matches, decoding escapes such as /%6Detrics and removing dot
		// segments; the server's mux redirects //metrics to /metrics, which
		// then meets the first rule. A metrics scraper in the cluster calls
		// the Service directly.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [IngressGateway.hosts.secrets]
				rules: [
					{matches: [{path: {type: "PathPrefix", value: "/metrics"}}]},
					{backendRefs: [{name: Name, port: SM.port}]},
				]
			}
		}

		// The SPA's client: public, so no secret, with the standard flow
		// alone. Its redirect is /pkce/verify, where the SPA finishes the
		// exchange, and its web origin is the server's, since the SPA calls
		// the token endpoint from the browser. The SPA sends PKCE, S256, on
		// its own; the Client has no field to require it, nor one for a
		// post-logout redirect, so logging out ends on Keycloak's page
		// rather than back at the UI. The client gets the realm's default
		// scopes, groups among them, and offline_access as an optional
		// one, which the SPA asks for by name with openid, profile, email
		// and groups.
		Client: (Name): {
			metadata: namespace: NS
			spec: {
				clientId:    SM.clientId
				type:        "public"
				description: SM.appName
				instanceRef: PlatformController.instance
				redirectUris: ["\(SM.url)/pkce/verify"]
				webOrigins: [SM.url]
			}
		}

		// The Client names the Instance in keycloak, another namespace,
		// which the platform controller allows only with a ReferenceGrant there,
		// from Clients in this namespace to that one Instance.
		ReferenceGrant: "\(Name)-clients": {
			apiVersion: "security.holos.run/v1alpha1"
			metadata: namespace: PlatformController.instance.namespace
			spec: {
				from: [{
					group:     "keycloak.holos.run"
					kind:      "Client"
					namespace: NS
				}]
				to: [{
					group: "keycloak.holos.run"
					kind:  "Instance"
					name:  PlatformController.instance.name
				}]
			}
		}
	}
}).artifact]

// Args are the server's flags (cli/cli.go at the release):
//
//   - --plain-http on :8080, since TLS ends at the gateway.
//   - --app-name, the product's name (SecretsManager.appName, Brand), the
//     page title and the SPA's sidebar, in place of the release's default,
//     Holos Secrets Manager.
//   - --namespace-prefix, the distribution's <slug>- in place of the
//     release's default, holos-, so the organization and project namespaces
//     are SecretsManager.platform's. The --metadata-domain default,
//     holos.run, the domain of the server's label and annotation keys, is
//     kept: it is the software's, as the holos.run/* keys
//     management-namespaces renders are.
//   - --origin, the public URL, from which the server derives the redirect
//     and post-logout URIs it hands the SPA.
//   - --issuer, the realm's. It must always be set: an empty issuer turns
//     authentication off.
//   - --client-id, the aud every ID token must carry.
//   - --ca-cert, the private root, added to the system pool.
//   - --roles-claim, the claim a person's roles, their groups by full path,
//     are read from.
//   - --disable-org-creation with --org-creator-roles: only platform owners
//     create organizations (Q55). Without the first, anyone who logs in may.
//
// Never --enable-insecure-dex, the embedded identity provider with
// auto-login, which is for local development alone.
let Args = [
	"--plain-http",
	"--listen=:\(SM.port)",
	"--app-name=\(SM.appName)",
	"--origin=\(SM.url)",
	"--issuer=\(Keycloak.issuer)",
	"--client-id=\(SM.clientId)",
	"--ca-cert=\(CACert)",
	"--roles-claim=\(SM.rolesClaim)",
	"--disable-org-creation",
	"--org-creator-roles=\(SM.owners)",
	"--namespace-prefix=\(SM.namespacePrefix)",
]
