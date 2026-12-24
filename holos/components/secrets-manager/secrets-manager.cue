package holos

import (
	"encoding/yaml"
	"list"
	"strings"
)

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

// CAMount is where trust-manager's private-ca ConfigMap is mounted, and
// CACert the private root's path in it. The server adds the root to the
// system pool for its calls to the issuer, discovery and JWKS, through the
// gateway, whose certificate the private CA issues.
let CAMount = "/etc/ssl/private-ca"
let CACert = "\(CAMount)/\(PrivateCA.bundleKey)"

let RBAC = SM.rbac
let SMB = PlatformAuthenticator.secretsManager

// The vendored release (vendor/<version>), for each version a cluster pins
// from 0.22.0 (SecretsManager.rbac): the kustomize bases of
// holos-run/secrets-manager, unmodified, each base's resource files without
// its kustomization.yaml. config/crd/bases as crd/, config/rbac as rbac/, and
// config/policy as policy/, without params.yaml, the base's example param,
// which this component writes from SecretsManager.rbac.param. config/monitoring
// is monitoring/, rendered on a cluster with a Prometheus (Monitoring).
// config/deploy is not vendored: the controller's Deployment and RBAC are
// written here, as the console's are, so they carry the distribution's names and
// the mesh's needs.
//
// 0.22.0's, from commit c4a8e49, vendored before the tag is pushed and as
// the release ships it. Diff vendor/0.22.0 against the v0.22.0 tag, and
// vendor the tag's files with their checksums if they differ, before any
// cluster pins 0.22.0. TestSecretsManagerVendor (holos/rendertest) holds
// every file of vendor/<version> to its checksum here, and every checksum to
// a file:
//
//	crd/secrets.holos.run_scheduledgrants.yaml   sha256:e6aa2a4daf527ee923b1cbe77227908512864ddc80d9caab5c8db39410dafcf9
//	rbac/creator_roles.yaml                      sha256:acc5909f0256c2395282dd44e70b153089a1aecff37d198317280fb96d0435f4
//	rbac/organization_roles.yaml                 sha256:9ddd952e5c66fc5a61ff59f01cd98931aebf67ec9bd2635b5a0c6f368a7379e1
//	rbac/project_roles.yaml                      sha256:571f75b192e0e80f7c82cbfdb909c22d58e186e1117c4e42dcf2ab1d5306b7cb
//	policy/controller_rbac.yaml                  sha256:455cad91fcf7f6335fdd1abf3d554526b3934da90484fc47ce4c4007c5a68dfe
//	policy/namespace_create.yaml                 sha256:82a5e63f574643fbf57c5a99d79a84437b00c8ceb279c545f12c6526bd6a049f
//	policy/namespace_unmanaged.yaml              sha256:e302d17c42831adbe35bd8b871b7f8d3b5fd0da9077980b69dd259ca3c5aeae6
//	policy/namespace_update.yaml                 sha256:5cdaf5e284f411a821af6c63a3e6ab3e1f7958bde41133fc6b4bc84aae6f6456
//	policy/param_guard.yaml                      sha256:a7ef7eb2f5612a7521887fefc1e88826fff1d1fe5dec828b3a5444763f43e5fe
//	policy/rolebinding_provenance.yaml           sha256:a06a984bfdd2a85d5559a83884c58d8e70d40a2720382e0ce8c4a8065e0fc5bb
//	policy/rolebinding_subjects.yaml             sha256:373fdb388c8db3e019c79bdb4107304bdc0257fbdd0b988200134f0a7d290667
//	policy/rolebinding_update.yaml               sha256:127e7d4ed26e45d96f8a400443121d8b968fadef9d9a2fd005259b3f80805b19
//	policy/scheduledgrant.yaml                   sha256:454edb766df3a2892f2dc6f6cce77485632f130ca4fb992aa72354fd2170213c
//	policy/secret.yaml                           sha256:51350fb5610d41f1ac8b59c45d06dc542caf14f36ee29a39cd4d40b6fb5464ae
//	policy/secret_delete.yaml                    sha256:5e19d7518b7003dd3e578b2f872daaccf65a6e1b17606924606d62db7f97a0f1
//	monitoring/console_prometheus_rule.yaml      sha256:fec27ced07ab722cc640abaa96e08582669d0b54ad4f1ac7f3f990e5e152a49e
//	monitoring/prometheus_rule.yaml              sha256:d517330526f04c17ca4d31696d96752af83c521447bae3f9447bb6c5a3a3b4f4
//	monitoring/service_monitor.yaml              sha256:ee5e3a2effba4fdab9bd1be500ae7f304f4bd6f3069327486f66b1a96fab8d28
//
// 0.23.1's, from commit 02baf54, the v0.23.1 tag's, the same files as
// 0.23.0's, which first added the console's Secrets ClusterRole to the
// controller fence, and the refusal of a person's RoleBinding of it, to two
// policies:
//
//	crd/secrets.holos.run_scheduledgrants.yaml   sha256:e6aa2a4daf527ee923b1cbe77227908512864ddc80d9caab5c8db39410dafcf9
//	rbac/creator_roles.yaml                      sha256:acc5909f0256c2395282dd44e70b153089a1aecff37d198317280fb96d0435f4
//	rbac/organization_roles.yaml                 sha256:9ddd952e5c66fc5a61ff59f01cd98931aebf67ec9bd2635b5a0c6f368a7379e1
//	rbac/project_roles.yaml                      sha256:571f75b192e0e80f7c82cbfdb909c22d58e186e1117c4e42dcf2ab1d5306b7cb
//	policy/controller_rbac.yaml                  sha256:de8f2400575a4adfd32b014806d1361b33a8f19318920a3351a32043d464f814
//	policy/namespace_create.yaml                 sha256:82a5e63f574643fbf57c5a99d79a84437b00c8ceb279c545f12c6526bd6a049f
//	policy/namespace_unmanaged.yaml              sha256:e302d17c42831adbe35bd8b871b7f8d3b5fd0da9077980b69dd259ca3c5aeae6
//	policy/namespace_update.yaml                 sha256:5cdaf5e284f411a821af6c63a3e6ab3e1f7958bde41133fc6b4bc84aae6f6456
//	policy/param_guard.yaml                      sha256:a7ef7eb2f5612a7521887fefc1e88826fff1d1fe5dec828b3a5444763f43e5fe
//	policy/rolebinding_provenance.yaml           sha256:a06a984bfdd2a85d5559a83884c58d8e70d40a2720382e0ce8c4a8065e0fc5bb
//	policy/rolebinding_subjects.yaml             sha256:7d1bd125ba0c7fc28d8e5a2e3cb93911582856d3a365df553ac379b853f42359
//	policy/rolebinding_update.yaml               sha256:127e7d4ed26e45d96f8a400443121d8b968fadef9d9a2fd005259b3f80805b19
//	policy/scheduledgrant.yaml                   sha256:454edb766df3a2892f2dc6f6cce77485632f130ca4fb992aa72354fd2170213c
//	policy/secret.yaml                           sha256:51350fb5610d41f1ac8b59c45d06dc542caf14f36ee29a39cd4d40b6fb5464ae
//	policy/secret_delete.yaml                    sha256:5e19d7518b7003dd3e578b2f872daaccf65a6e1b17606924606d62db7f97a0f1
//	monitoring/console_prometheus_rule.yaml      sha256:fec27ced07ab722cc640abaa96e08582669d0b54ad4f1ac7f3f990e5e152a49e
//	monitoring/prometheus_rule.yaml              sha256:d517330526f04c17ca4d31696d96752af83c521447bae3f9447bb6c5a3a3b4f4
//	monitoring/service_monitor.yaml              sha256:ee5e3a2effba4fdab9bd1be500ae7f304f4bd6f3069327486f66b1a96fab8d28
let Vendor = "vendor/\(SM.version)"

// Before 0.22.0 (SecretsManager.rbac) the component is CUE resources alone.
// From it, the vendored files are rendered beside them, and Argo CD does not
// prune the CRD: deleting it deletes every ScheduledGrant, and with them the
// grants that start later.
holos: spec: tasks: {
	if RBAC.released {Files.tasks}
	if !RBAC.released {(#ResourcesTasks & Artifact).tasks}
}

let Files = #FileTasks & Artifact & {
	files: [for F in [
		"crd/secrets.holos.run_scheduledgrants",
		"rbac/project_roles",
		"rbac/organization_roles",
		"rbac/creator_roles",
		"policy/param_guard",
		"policy/namespace_create",
		"policy/namespace_unmanaged",
		"policy/namespace_update",
		"policy/secret",
		"policy/secret_delete",
		"policy/scheduledgrant",
		"policy/controller_rbac",
		"policy/rolebinding_provenance",
		"policy/rolebinding_subjects",
		"policy/rolebinding_update",
		if Monitoring.enabled for F in ["service_monitor", "prometheus_rule", "console_prometheus_rule"] {"monitoring/\(F)"},
	] {"\(Vendor)/\(F).yaml"}]

	patches: [{
		target: {
			group: "apiextensions.k8s.io"
			kind:  "CustomResourceDefinition"
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: "any"
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
		})
	}]
}

let Artifact = {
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
		//   - SM.secretsRole, secrets. Before 0.23.0 it is bound by a
		//     RoleBinding in each project namespace git renders, beside the
		//     namespace (components/management-namespaces), so
		//     seabank-prj-platform alone for now, and a project made in the
		//     UI has a namespace but no access to its secrets, and the UI
		//     fails on them, until git adds its RoleBinding. From 0.23.0
		//     (SecretsManager.rbac.controllerBindsConsole) the controller,
		//     below, binds it in every project Namespace, git's and the UI's
		//     alike, in every mode.
		//
		// A ProjectClaim renders no Secrets Manager project yet (interview
		// Q64); rendering one for each claim is the tech debt item
		// secrets-manager-project-for-each-projectclaim. The
		// namespace writes are still cluster wide: the ServiceAccount may
		// update or delete any Namespace in the cluster, and deleting one
		// deletes everything in it, Keycloak's included. A
		// ValidatingAdmissionPolicy holding its namespace writes to
		// SM.namespacePrefix namespaces with the server's labels is open
		// hardening.
		//
		// From 0.22.0 (SecretsManager.rbac) the ServiceAccount's rights are
		// the release's console overlay (config/deploy/console/<mode>) of
		// SecretsManager.rbac.consoleRights, which is the mode but during a
		// move between shadow and kubernetes. With annotations' and shadow's
		// it keeps these, with patch, which migrate --reverse writes the
		// share annotations with, impersonating it. With kubernetes' the
		// console calls the API as the person, so the ServiceAccount only
		// lists namespaces, to find organizations and projects, and
		// SM.secretsRole and git's RoleBindings of it are not rendered; from
		// 0.23.0 the controller's RoleBindings of it stay, and grant nothing
		// while it is not rendered. In every mode it reads the param, below.
		ServiceAccount: (Name): metadata: namespace: NS
		ClusterRole: (Name): rules: [{
			apiGroups: [""]
			resources: ["namespaces"]
			verbs: [
				if !RBAC.released {["get", "list", "create", "update", "delete"]},
				if RBAC.serviceAccountWrites {["get", "list", "create", "update", "patch", "delete"]},
				["list"],
			][0]
		}]
		if RBAC.serviceAccountWrites {
			ClusterRole: (SM.secretsRole): rules: [{
				apiGroups: [""]
				resources: ["secrets"]
				verbs: [
					if !RBAC.released {["get", "list", "create", "update", "delete"]},
					["get", "list", "create", "update", "patch", "delete"],
				][0]
			}]
		}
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
			metadata: {
				namespace: NS
				if Monitoring.enabled {labels: Labels}
			}
			spec: {
				selector: Labels
				ports: [{name: "http", port: SM.port, targetPort: "http"}]
			}
		}

		// The console's metrics, on a cluster with a Prometheus. The release
		// has none for the console, only for the controller (monitoring/).
		if Monitoring.enabled {
			ServiceMonitor: (Name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: Labels
					endpoints: [{port: "http"}]
				}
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

		// The admission policies' param (SecretsManager.rbac.param), one
		// per install, from the values the console and the controller run
		// with: the namespace prefixes, the metadata domain, the prefix of
		// every person and group, the two ServiceAccounts the policies
		// exempt, and the mode marker; and the platform's ServiceAccounts and
		// the Namespaces they are exempt in, in part, Argo CD's application
		// controller and the organizations and projects git owns
		// (SecretsManager.rbac.platform). Every binding with a param refuses
		// what it matches while the param is missing, and Argo CD applies a
		// ConfigMap before the policies and their bindings. The param guard
		// lets only cluster administrators and holders of
		// policyparams.secrets.holos.run write it: Argo CD's application
		// controller holds every verb on every resource, so it may.
		if RBAC.released {
			ConfigMap: (RBAC.param.name): {
				metadata: {
					namespace: RBAC.param.namespace
					labels: {
						"app.kubernetes.io/name":      Name
						"app.kubernetes.io/component": "policy"
					}
					annotations: (RBAC.param.marker): RBAC.mode
				}
				data: {
					namespacePrefix:          SM.namespacePrefix
					organizationPrefix:       SM.organizationPrefix
					projectPrefix:            SM.projectPrefix
					metadataDomain:           SM.metadataDomain
					subjectPrefix:            RBAC.subjectPrefix
					consoleServiceAccount:    RBAC.console.user
					controllerServiceAccount: RBAC.controller.user
					platformServiceAccounts:  strings.Join(RBAC.platform.serviceAccounts, ",")
					platformNamespaces:       strings.Join(RBAC.platform.namespaces, ",")
				}
			}

			// The console reads the marker on the param, in every mode.
			Role: (Name): {
				metadata: namespace: NS
				rules: [{
					apiGroups: [""]
					resources: ["configmaps"]
					resourceNames: [RBAC.param.name]
					verbs: ["get", "list", "watch"]
				}]
			}
			RoleBinding: (Name): {
				metadata: namespace: NS
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     Name
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      Name
					namespace: NS
				}]
			}

			// The controller (holos-run/secrets-manager docs/controller.md):
			// secrets-manager controller, the console's image with its
			// subcommand, which keeps the RBAC of organizations, projects
			// and Secrets: it binds an organization's or project's creator
			// owner, keeps the per-secret Roles, applies a project's default
			// sharing, writes a ScheduledGrant's RoleBinding when it starts,
			// deletes a RoleBinding past its expiry, and in the shadow mode
			// converts the share annotations into RoleBindings. In the
			// annotations mode it writes no grant, and still deletes expired
			// grants. From 0.23.0 it also binds SM.secretsRole to the
			// console in each project Namespace, in every mode, as
			// RBAC.console.user, its --console-user. Its ServiceAccount and RBAC are the release's
			// config/deploy/controller, by the release's names, which the
			// controller fence policy names. It is Tier-0: it holds bind and
			// escalate, which that policy fences to organization and project
			// Namespaces, per-secret Roles and holos roleRefs.
			ServiceAccount: (RBAC.controller.name): metadata: namespace: NS
			ClusterRole: (RBAC.controller.name): rules: [
				// Organization and project Namespaces, and the controller's
				// markers on them.
				{
					apiGroups: [""]
					resources: ["namespaces"]
					verbs: ["get", "list", "watch", "update", "patch"]
				},
				// Secret metadata only: it watches Secrets metadata-only, so
				// its cache never holds Secret data. RBAC cannot say
				// metadata-only, so this would also list and watch Secrets
				// with their data, in every Namespace; it holds no get.
				{
					apiGroups: [""]
					resources: ["secrets"]
					verbs: ["list", "watch"]
				},
				// Per-secret Roles, and the RoleBindings of grants. The
				// per-secret Roles grant what the controller does not hold,
				// and their names are not known in advance.
				{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["roles", "rolebindings"]
					verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
				},
				{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["roles"]
					verbs: ["bind", "escalate"]
				},
				// The holos ClusterRoles, to bind them and to re-check, when a
				// ScheduledGrant starts, that its requester still holds the
				// role as it is then.
				{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["clusterroles"]
					resourceNames: [
						"holos-project-viewer",
						"holos-project-editor",
						"holos-project-owner",
						"holos-org-viewer",
						"holos-org-editor",
						"holos-org-owner",
					]
					verbs: ["bind", "get"]
				},
				// From 0.23.0, the console's rights on Secrets, to bind them
				// in each project Namespace. It holds none of the role's
				// rules, and never reviews it, so needs no get.
				if RBAC.controllerBindsConsole {
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["clusterroles"]
					resourceNames: [SM.secretsRole]
					verbs: ["bind"]
				},
				{
					apiGroups: ["secrets.holos.run"]
					resources: ["scheduledgrants"]
					verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
				},
				{
					apiGroups: ["secrets.holos.run"]
					resources: ["scheduledgrants/status"]
					verbs: ["get", "update", "patch"]
				},
				// The re-check of a ScheduledGrant's requester, one review
				// for each permission of the role, and each metrics scrape's
				// TokenReview and SubjectAccessReview.
				{
					apiGroups: ["authorization.k8s.io"]
					resources: ["subjectaccessreviews"]
					verbs: ["create"]
				},
				{
					apiGroups: ["authentication.k8s.io"]
					resources: ["tokenreviews"]
					verbs: ["create"]
				},
				{
					apiGroups: ["", "events.k8s.io"]
					resources: ["events"]
					verbs: ["create", "patch"]
				},
			]
			ClusterRoleBinding: (RBAC.controller.name): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     RBAC.controller.name
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      RBAC.controller.name
					namespace: NS
				}]
			}
			// Its leader election Lease, and the marker on the param.
			Role: (RBAC.controller.name): {
				metadata: namespace: NS
				rules: [
					{
						apiGroups: ["coordination.k8s.io"]
						resources: ["leases"]
						verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
					},
					{
						apiGroups: [""]
						resources: ["configmaps"]
						resourceNames: [RBAC.param.name]
						verbs: ["get", "list", "watch"]
					},
				]
			}
			RoleBinding: (RBAC.controller.name): {
				metadata: namespace: NS
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     RBAC.controller.name
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      RBAC.controller.name
					namespace: NS
				}]
			}
			// Reading the controller's metrics, which it serves over HTTPS
			// only to a bearer token the API server authenticates and
			// authorizes for get on /metrics. Nothing is bound to it here:
			// the platform's Prometheus has the right from its own role
			// (components/kube-prometheus-stack).
			ClusterRole: "\(RBAC.controller.name)-metrics-reader": rules: [{
				nonResourceURLs: ["/metrics"]
				verbs: ["get"]
			}]

			// Two replicas, preferably on two nodes, as the authenticator's
			// manager has: one reconciles, and the other takes the Lease
			// when it goes. A cluster may run one (#Cluster.sizing). Both
			// serve metrics, with a self-signed certificate, and probes.
			// It reaches the API server alone, which every pod reaches as
			// it does, so it mounts no root. It runs with the console's
			// prefixes and domain and the param's subject prefix and
			// controller user, as the release requires, and from 0.23.0 the
			// param's console user.
			Deployment: (RBAC.controller.name): {
				metadata: namespace: NS
				spec: {
					replicas: Cluster.sizing.replicas.secretsManagerController
					selector: matchLabels: RBAC.controller.labels
					template: {
						metadata: labels: RBAC.controller.labels
						spec: {
							serviceAccountName: RBAC.controller.name
							securityContext: {
								runAsNonRoot: true
								runAsUser:    65532
								runAsGroup:   65532
								seccompProfile: type: "RuntimeDefault"
							}
							topologySpreadConstraints: [{
								maxSkew:           1
								topologyKey:       "kubernetes.io/hostname"
								whenUnsatisfiable: "ScheduleAnyway"
								labelSelector: matchLabels: RBAC.controller.labels
							}]
							containers: [{
								name:  "controller"
								image: SM.image
								args: [
									"controller",
									"--leader-elect",
									"--leader-election-namespace=\(NS)",
									"--metrics-bind-address=:\(ControllerPorts.https)",
									"--health-probe-bind-address=:\(ControllerPorts.probes)",
									"--namespace-prefix=\(SM.namespacePrefix)",
									"--organization-prefix=\(SM.organizationPrefix)",
									"--project-prefix=\(SM.projectPrefix)",
									"--metadata-domain=\(SM.metadataDomain)",
									"--subject-prefix=\(RBAC.subjectPrefix)",
									"--controller-user=\(RBAC.controller.user)",
									if RBAC.controllerBindsConsole {"--console-user=\(RBAC.console.user)"},
									"--policy-namespace=\(RBAC.param.namespace)",
									"--policy-param=\(RBAC.param.name)",
								]
								ports: [
									{name: "https", containerPort: ControllerPorts.https},
									{name: "probes", containerPort: ControllerPorts.probes},
								]
								// The kubelet's probes reach an ambient pod
								// from 169.254.7.127, which cilium-resources'
								// policy admits.
								livenessProbe: httpGet: {
									path: "/healthz"
									port: "probes"
								}
								readinessProbe: httpGet: {
									path: "/readyz"
									port: "probes"
								}
								resources: {
									requests: {cpu: "10m", memory: "64Mi"}
									limits: memory: "256Mi"
								}
								securityContext: {
									allowPrivilegeEscalation: false
									readOnlyRootFilesystem:   true
									capabilities: drop: ["ALL"]
								}
							}]
						}
					}
				}
			}

			// Both replicas' metrics, over HTTPS, for a scraper in the
			// cluster, with the labels that the release's ServiceMonitor
			// selects it by.
			Service: (RBAC.controller.name): {
				metadata: {
					namespace: NS
					if Monitoring.enabled {
						labels: {
							"app.kubernetes.io/name":      Name
							"app.kubernetes.io/component": "controller"
						}
					}
				}
				spec: {
					selector: RBAC.controller.labels
					ports: [{name: "https", port: ControllerPorts.https, targetPort: "https"}]
				}
			}

			// Who may create organizations in the kubernetes mode, where the
			// console creates one as the person: holos-org-creator, the
			// create organizations.secrets.holos.run the Namespace admission
			// policy checks, and holos-namespace-creator, create
			// namespaces, bound to the groups of SecretsManager.orgCreators,
			// as the authenticator names them (PlatformAuthenticator.#Group),
			// the groups --org-creator-roles names in the annotations and
			// shadow modes. With none, nothing is bound, and no one may: never
			// system:authenticated. A project's creator needs create
			// namespaces too, and holds create projects.secrets.holos.run
			// only as an owner of its organization (holos-org-owner), so
			// for now only these groups create projects in the kubernetes
			// mode.
			if len(SM.orgCreators) > 0 {
				for ROLE in ["holos-org-creator", "holos-namespace-creator"] {
					ClusterRoleBinding: (ROLE): {
						roleRef: {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "ClusterRole"
							name:     ROLE
						}
						subjects: [for G in SM.orgCreators {
							apiGroup: "rbac.authorization.k8s.io"
							kind:     "Group"
							name: (PlatformAuthenticator.#Group & {claim: G}).out
						}]
					}
				}
			}

			// holos-unmanaged-namespace-creator, create
			// unmanagednamespaces.secrets.holos.run, which the policy
			// holos-secrets-manager-namespace-unmanaged requires of a user who
			// creates a Namespace that is not an organization or project, is
			// bound to no one: the policy leaves ServiceAccounts, Argo CD,
			// KRO and Kargo among them, to RBAC alone, and the people who
			// create Namespaces, the site's owners, hold it as cluster-admin.
		}
	}
}

// ControllerPorts are the controller's metrics port, over HTTPS, and its
// probes' port, the release's defaults.
let ControllerPorts = {
	https:  8443
	probes: 8081
}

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
//     create organizations (Q55), SecretsManager.orgCreators. Without the
//     first, anyone who logs in may.
//
// From 0.22.0 (SecretsManager.rbac), the flags of the authorization modes:
//
//   - --organization-prefix, --project-prefix and --metadata-domain, the
//     release's defaults, set as the param carries them, which the
//     controller runs with too.
//   - --authorization-mode, the ceiling, SecretsManager.rbac.mode, which the
//     marker on the param moves with. SecretsManager.rbac.consoleRights
//     never moves it: a flag lowered before migrate --reverse has rebuilt
//     the share annotations would run the console in shadow from the stale
//     ones.
//   - --policy-namespace and --policy-param, the param the console reads
//     the marker from, their defaults.
//   - --subject-prefix, the prefix of every person and group,
//     PlatformAuthenticator's, which the kubernetes mode binds a new
//     Secret's grants with.
//   - Where the authenticator has a Backend for the console
//     (PlatformAuthenticator.secretsManager): --kubernetes-backend-url, its
//     URL, which the shadow and kubernetes modes call the Kubernetes API
//     through as the person; --kubernetes-backend-ca-file, the private root,
//     which issues the Backend's certificate, the file --ca-cert names; and
//     --require-email-verified, true, as the Backend's
//     oidc.requireEmailVerified is.
//
// Never --enable-insecure-dex, the embedded identity provider with
// auto-login, which is for local development alone.
let Args = list.Concat([[
	"--plain-http",
	"--listen=:\(SM.port)",
	"--app-name=\(SM.appName)",
	"--origin=\(SM.url)",
	"--issuer=\(Keycloak.issuer)",
	"--client-id=\(SM.clientId)",
	"--ca-cert=\(CACert)",
	"--roles-claim=\(SM.rolesClaim)",
	"--disable-org-creation",
	"--org-creator-roles=\(strings.Join(SM.orgCreators, ","))",
	"--namespace-prefix=\(SM.namespacePrefix)",
], RBACArgs])

let RBACArgs = [
	if RBAC.released for A in [
		"--organization-prefix=\(SM.organizationPrefix)",
		"--project-prefix=\(SM.projectPrefix)",
		"--metadata-domain=\(SM.metadataDomain)",
		"--authorization-mode=\(RBAC.mode)",
		"--policy-namespace=\(RBAC.param.namespace)",
		"--policy-param=\(RBAC.param.name)",
		"--subject-prefix=\(RBAC.subjectPrefix)",
	] {A},
	if RBAC.released && SMB.enabled for A in [
		"--kubernetes-backend-url=\(SMB.url)",
		"--kubernetes-backend-ca-file=\(CACert)",
		"--require-email-verified=true",
	] {A},
]
