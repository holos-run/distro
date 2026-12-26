package holos

import (
	"list"
	"strings"
)

// coder is upstream Coder's Community edition at https://coder.marina.bank.internal
// (Coder, components/coder.cue; docs/coder.md), on a cluster that names it:
// coderd as one plain Deployment from Coder's own image, by digest, its
// database a one-instance CloudNativePG cluster, sign-in through the realm by
// OIDC alone, and the workspace kind its template writes. Holos neither builds
// nor redistributes Coder, which is AGPL-3.0, and does not support it: support
// is Coder's. This component writes Coder's Deployment itself rather than
// vendoring Coder's Helm chart, which is part of Coder's AGPL source.
//
// A workspace is one OnyxWorkspace in the workspace claim's namespace, which
// the template's Terraform writes as Coder's provisioner and KRO expands, from
// the ResourceGraphDefinition here, into the workspace's pod, its home volume
// and its NetworkPolicy. So what a workspace is lives in KRO, and the
// provisioner holds a Role on that one kind in that one namespace, nothing
// else. The pod is an ordinary runc pod on the workspace pool, unprivileged,
// with no Docker: Onyx's own dev container beside PostgreSQL, Valkey,
// OpenSearch and the model server, each bound to the pod's loopback.
//
// Every kind's CRD comes from an earlier component: Cluster from
// cloudnative-pg, ExternalSecret and the generators from external-secrets,
// Client and the security.holos.run ReferenceGrant from holos-controller,
// HTTPRoute from gateway-api, ResourceGraphDefinition from kro.

let C = Coder
let W = C.workspace
let NS = C.namespace
let Name = C.name
let Labels = {"app.kubernetes.io/name": Name}

// Site and PostgreSQLImage are lets, since Cluster inside the resources is
// CloudNativePG's kind. The database's image is pinned by tag
// (pins.coder.postgresql), as quay's is, so an operator upgrade does not move
// it to a new major version by itself.
let Site = Cluster.site
let PostgreSQLImage = "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.coder.postgresql)"

// DB is the CloudNativePG cluster's name and its owner's Secret's, from
// #GeneratedSecret, as quay's is. CloudNativePG names its read-write Service
// <name>-rw. The database and its owner are both coder.
let DB = "coder-db"
let Database = "coder"
let Owner = "coder"

// CAMount is where the private root is mounted in coderd, a directory that
// SSL_CERT_DIR adds to the image's own, so coderd trusts Keycloak's
// certificate, which the private CA issued, as it trusts every public one.
let CAMount = "/etc/holos/private-ca"

// Restricted is the container security context every container here has.
let Restricted = {
	allowPrivilegeEscalation: false
	capabilities: drop: ["ALL"]
}

// Only a cluster that names it renders it, so that cue vet, which evaluates it
// for the example cluster, passes there (tags.cue).
holos: spec: tasks: {if Coder.enabled {(#ResourcesTasks & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		// Outside the mesh, as kagent's is: coderd's NetworkPolicy, below,
		// is its boundary, and it names each destination by its own port.
		Namespace: (NS): metadata: labels: IngressGateway.routes & {
			"pod-security.kubernetes.io/enforce": "baseline"
		}

		// The agent tokens' namespace: Secrets alone, which the template
		// writes, one per workspace, and KRO reads (Coder.agentNamespace).
		// Nothing runs in it.
		Namespace: (C.agentNamespace): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		// The database: one instance, one volume on the default class, a
		// bootstrap initdb that makes the coder database owned by coder with
		// the password from coder-db, as quay's. Argo CD does not prune it:
		// it holds every user, template and workspace's state. No
		// PodDisruptionBudget, for the reason quay-db has none.
		Cluster: (DB): {
			metadata: {
				namespace: NS
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
			spec: {
				instances: 1
				enablePDB: false
				imageName: PostgreSQLImage
				storage: size: "10Gi"
				bootstrap: initdb: {
					database: Database
					owner:    Owner
					secret: name: DB
				}
				resources: {
					requests: {cpu: "100m", memory: "256Mi"}
					limits: memory: "1Gi"
				}
			}
		}

		// coderd's ServiceAccount, which its provisioner daemons run
		// Terraform as: the token stays mounted, and its grants are the
		// Roles in the workspace and agent namespaces and the CRD reader,
		// below (Coder.provisioner).
		ServiceAccount: (Name): metadata: namespace: NS

		Deployment: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				replicas: 1
				// Recreate: a new release migrates the schema the old pod
				// is still using.
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName: Name
						securityContext: {
							runAsNonRoot: true
							runAsUser:    C.uid
							runAsGroup:   C.uid
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: C.image
							env: [
								{name: "CODER_HTTP_ADDRESS", value: "0.0.0.0:\(C.port)"},
								{name: "CODER_ACCESS_URL", value: C.url},
								// The database's password, then the URL that
								// names it: the kubelet expands $(VAR) from an
								// earlier entry. The password is letters and
								// digits, so it needs no escaping.
								{name: "CODER_DB_PASSWORD", valueFrom: secretKeyRef: {name: DB, key: "password"}},
								{name: "CODER_PG_CONNECTION_URL", value: "postgres://\(Owner):$(CODER_DB_PASSWORD)@\(DB)-rw.\(NS).svc:5432/\(Database)?sslmode=require"},
								// Sign-in is the realm's alone: OIDC, with
								// password sign-in off. A first sign-in makes
								// the user, named for preferred_username, in
								// the site's email domain.
								{name: "CODER_OIDC_ISSUER_URL", value: Keycloak.issuer},
								{name: "CODER_OIDC_CLIENT_ID", value: C.clientId},
								{name: "CODER_OIDC_CLIENT_SECRET", valueFrom: secretKeyRef: C.oidcSecret},
								{name: "CODER_OIDC_EMAIL_DOMAIN", value: Site.emailDomain},
								// The realm's groups scope, whose claim
								// carries full paths, and the allow list
								// of the groups that may sign in
								// (Coder.allowedGroups).
								{name: "CODER_OIDC_SCOPES", value: "openid,profile,email,\(Keycloak.groupsClaim)"},
								{name: "CODER_OIDC_GROUP_FIELD", value: Keycloak.groupsClaim},
								{name: "CODER_OIDC_ALLOWED_GROUPS", value: strings.Join(C.allowedGroups, ",")},
								{name: "CODER_OIDC_ALLOW_SIGNUPS", value: "true"},
								{name: "CODER_OIDC_SIGN_IN_TEXT", value: "Sign in with \(Brand.name)"},
								{name: "CODER_DISABLE_PASSWORD_AUTH", value: "true"},
								// Coder's own GitHub sign-in, through an app
								// of coder.com, is on unless it is turned
								// off. It would let a GitHub account sign
								// in, and set up the first Owner, past the
								// realm and its groups.
								{name: "CODER_OAUTH2_GITHUB_DEFAULT_PROVIDER_ENABLE", value: "false"},
								{name: "CODER_SECURE_AUTH_COOKIE", value: "true"},
								// A workspace reaches coderd through the
								// ingress Gateway alone, over HTTPS, so its
								// connections are relayed by coderd's DERP
								// server; no STUN.
								{name: "CODER_DERP_SERVER_STUN_ADDRESSES", value: "disable"},
								{name: "CODER_TELEMETRY_ENABLE", value: "false"},
								{name: "CODER_UPDATE_CHECK", value: "false"},
								// The private root beside the image's roots,
								// for the calls to Keycloak.
								{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(CAMount)"},
							]
							ports: [{name: "http", containerPort: C.port}]
							// The first start migrates the schema before
							// anything serves.
							startupProbe: {
								httpGet: {path: "/healthz", port: "http"}
								periodSeconds:    10
								failureThreshold: 60
							}
							readinessProbe: httpGet: {path: "/healthz", port: "http"}
							livenessProbe: httpGet: {path: "/healthz", port: "http"}
							// coderd and its three provisioner daemons,
							// each of which runs terraform for a build.
							resources: {
								requests: {cpu: "250m", memory: "512Mi"}
								limits: memory: "2Gi"
							}
							securityContext: Restricted
							volumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
						}]
						volumes: [{name: "private-ca", configMap: {
							name: PrivateCA.bundle
							items: [{key: PrivateCA.bundleKey, path: "private-ca.crt"}]
						}}]
					}
				}
			}
		}

		Service: (Name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				selector: Labels
				ports: [{name: "http", port: C.port, targetPort: "http"}]
			}
		}

		// coderd's boundary, outside the mesh: it admits the ingress
		// Gateway's pods alone, and may reach the cluster's DNS, its
		// database, the ingress Gateway, through which it reaches Keycloak,
		// and the internet on 443, for the Terraform registry, and no private
		// address; and, by the CiliumNetworkPolicy below, the API server,
		// where its provisioner writes workspaces. The Gateway's Service
		// address is translated to its pods before the policy applies. The
		// kubelet's probes come from the node, which Cilium always admits.
		NetworkPolicy: (Name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: Labels
				policyTypes: ["Ingress", "Egress"]
				ingress: [{
					from: [GatewayPods]
					ports: [{protocol: "TCP", port: C.port}]
				}]
				egress: [
					DNSEgress,
					{
						to: [{podSelector: matchLabels: "cnpg.io/cluster": DB}]
						ports: [{protocol: "TCP", port: 5432}]
					},
					{
						to: [GatewayPods]
						ports: [{protocol: "TCP", port: 443}]
					},
					InternetEgress,
				]
			}
		}

		// The API server, by Cilium's kube-apiserver identity rather than
		// its address, as the render worker reaches it: a host-network
		// static pod, which the Service address of kubernetes translates to
		// before the policy applies. Cilium allows what either policy
		// allows.
		CiliumNetworkPolicy: "\(Name)-apiserver": {
			apiVersion: "cilium.io/v2"
			kind:       "CiliumNetworkPolicy"
			metadata: namespace: NS
			spec: {
				endpointSelector: matchLabels: Labels
				egress: [{
					toEntities: ["kube-apiserver"]
					toPorts: [{ports: [{port: "\(APIServer.port)", protocol: "TCP"}]}]
				}]
			}
		}

		// Every path, the dashboard, the API and the workspace agents'
		// connections, to coderd.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [C.host]
				rules: [{backendRefs: [{name: Name, port: C.port}]}]
			}
		}

		// Coder's client: confidential, standard flow alone, with Coder's
		// one OIDC callback. The controller generates the secret once and
		// delivers it to coder-oidc here.
		Client: (Name): {
			metadata: namespace: NS
			spec: {
				clientId:    C.clientId
				type:        "confidential"
				description: "Coder"
				instanceRef: PlatformController.instance
				redirectUris: ["\(C.url)/api/v2/users/oidc/callback"]
				secretRef: C.oidcSecret
			}
		}

		// The Client names the Instance in keycloak, another namespace,
		// which the platform controller allows only with a ReferenceGrant
		// there.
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

		// The workspace kind's definition (Workspace, below).
		ResourceGraphDefinition: (W.definition): Workspace

		// KRO's role for the kind it generates: it watches the instances
		// and writes their status, and stamps its labels and finalizer.
		ClusterRole: "\(KRO.release):\(W.definition)": {
			metadata: labels: (KRO.aggregateLabel): "true"
			rules: [{
				apiGroups: [W.group]
				resources: [W.plural, "\(W.plural)/status"]
				verbs: ["get", "list", "watch", "update", "patch"]
			}]
		}

		// A workspace is Coder's to write, and the claim's people may read
		// it: a read role that aggregates into view, edit and admin, and no
		// role that writes it, as for any kind an owner must not write.
		ClusterRole: "\(W.definition)-view": {
			metadata: labels: {
				"rbac.authorization.k8s.io/aggregate-to-view":  "true"
				"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
				"rbac.authorization.k8s.io/aggregate-to-admin": "true"
			}
			rules: [{
				apiGroups: [W.group]
				resources: [W.plural]
				verbs: ["get", "list", "watch"]
			}]
		}

		// The provisioner's access: every verb Terraform's kubernetes_manifest
		// uses on the workspace kind, in the workspace namespace, and no
		// other kind. A workspace's pod, volume, NetworkPolicy and token
		// Secret are KRO's writes, not Coder's.
		Role: (C.provisioner.role): {
			metadata: namespace: W.namespace
			rules: [{
				apiGroups: [W.group]
				resources: [W.plural]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}]
		}
		RoleBinding: (C.provisioner.role): {
			metadata: namespace: W.namespace
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     C.provisioner.role
			}
			subjects: [Provisioner]
		}

		// The agent tokens: the template writes one Secret a workspace in
		// the agents' namespace, which holds nothing else, so these verbs
		// reach no Secret but the tokens. A Role cannot name Secrets the
		// template has not made yet: create takes no resourceNames, and the
		// names are the workspaces'.
		Role: (C.provisioner.agentRole): {
			metadata: namespace: C.agentNamespace
			rules: [{
				apiGroups: [""]
				resources: ["secrets"]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}]
		}
		RoleBinding: (C.provisioner.agentRole): {
			metadata: namespace: C.agentNamespace
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     C.provisioner.agentRole
			}
			subjects: [Provisioner]
		}

		// kubernetes_manifest reads the CRD of the kind it writes when it
		// plans, for the kind's schema: CRDs are cluster-scoped, so this is
		// a ClusterRole, and it reads them alone.
		ClusterRole: (C.provisioner.crdRole): rules: [{
			apiGroups: ["apiextensions.k8s.io"]
			resources: ["customresourcedefinitions"]
			verbs: ["get", "list", "watch"]
		}]
		ClusterRoleBinding: (C.provisioner.crdRole): {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     C.provisioner.crdRole
			}
			subjects: [Provisioner]
		}

		// Who writes a workspace: Coder's
		// provisioner; KRO, which may change its finalizers and stamp its
		// own labels; the garbage collector and the namespace controller,
		// which delete one with its namespace; and system:masters, the
		// cluster's break glass. Every other write is refused, the claim's
		// owners' included, so a workspace is one Coder made.
		ValidatingAdmissionPolicy: "\(W.definition)-writers": spec: {
			let U = KRO.admission.users
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [W.group]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: [W.plural]
			}]
			variables: list.Concat([[
				{name: "user", expression: "request.userInfo.username"},
			], (#InstanceMetadataOnly & {keys: KRO.admission.instanceKeys, exact: [KRO.admission.managedBy]}).variables, #FinalizersOnly.variables])
			validations: [{
				expression: strings.Join([
					"variables.user == '\(C.provisioner.username)'",
					"(variables.user == '\(U.kro)' && variables.metadataOnly)",
					"((variables.user == '\(U.garbageCollector)' || variables.user == '\(U.namespaceController)') && (request.operation == 'DELETE' || variables.finalizersOnly))",
					"'system:masters' in request.userInfo.groups",
				], " || ")
				messageExpression: "'Only Coder writes an \(W.kind), and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': open, stop or delete the workspace in Coder (docs/coder.md).'"
				reason:            "Forbidden"
			}]
		}
		ValidatingAdmissionPolicyBinding: "\(W.definition)-writers": spec: {
			policyName: "\(W.definition)-writers"
			validationActions: ["Deny"]
		}
	}

	resources: (#GeneratedSecret & {
		name:      DB
		namespace: NS
		username:  Owner
	}).resources
}).tasks
}}

// Workspace is the ResourceGraphDefinition of the workspace kind,
// OnyxWorkspace, namespaced, in workspaces.holos.run: an instance is one Coder
// workspace, which the template writes in the workspace claim's namespace,
// and KRO writes its children in the same namespace, which kro-child-guard
// holds them to (components/kro).
//
//   - agentToken, the build's agent token Secret, which the template writes
//     in Coder.agentNamespace and the instance names, and agentSecret, its
//     copy in the workspace's namespace, which the pod mounts and reads
//     through CODER_AGENT_TOKEN_FILE. The token is in no spec, the
//     instance's or the pod's.
//   - home, a PersistentVolumeClaim on the default class, mounted at the dev
//     user's home: the clone, the virtualenv, node_modules, and the
//     sidecars' data under ~/.holos-workspace. It lives as long as the
//     workspace, across stops.
//   - pod, the workspace's one pod, while spec.running is true: KRO
//     re-evaluates includeWhen and prunes the pod when a stop sets it false,
//     so a Coder stop is the pod's deletion. The pod is named for the build
//     (spec.build), so a start makes a new pod even while the old one is
//     still terminating, and a pod's spec, which cannot change in place,
//     never has to. A Pod, not a Deployment: the only Deployments KRO may
//     write here are the Apps' (kro-app-kinds-guard).
//   - networkPolicy, which admits nothing to the pod and lets it reach the
//     cluster's DNS, the ingress Gateway, through which its agent dials
//     coderd at the access URL, and the internet on 443 alone.
//
// The agent's token is the build's, good for that build's agent alone. The
// claim's editors may read the workspace namespace's Secrets and exec into
// its pods, so a teammate may act in another's workspace, within the team
// (docs/coder.md).
let Workspace = {
	metadata: {
		name: W.definition
		annotations: "argocd.argoproj.io/sync-wave": "1"
	}
	spec: {
		schema: {
			apiVersion: W.version
			kind:       W.kind
			group:      W.group
			plural:     W.plural
			scope:      "Namespaced"
			additionalPrinterColumns: [
				{jsonPath: ".spec.owner", name: "Owner", type: "string"},
				{jsonPath: ".spec.running", name: "Running", type: "boolean"},
				{jsonPath: ".metadata.creationTimestamp", name: "Age", type: "date"},
			]
			spec: {
				owner:      #"string | required=true immutable=true maxLength=63 description="The Coder username of the workspace's owner.""#
				running:    #"boolean | default=true description="Whether the workspace runs: Coder's start sets it true and its stop false, which deletes the pod and keeps the home volume.""#
				storage:    #"string | default="\#(W.storage)" pattern="^[1-9][0-9]*Gi$" description="The home volume's size, in Gi. It may grow, never shrink.""#
				image:      #"string | default="\#(C.images.dev)" description="The dev container's image, Onyx's dev container by digest unless the template names another.""#
				repository: #"string | default="\#(W.repository)" description="The repository the workspace clones into ~/onyx on its first start.""#
				branch:     #"string | default="\#(W.branch)" description="The branch it clones.""#
				build:      #"string | required=true pattern="^[0-9a-f]{10}$" description="The build's short name, which names the pod, so each start after a stop makes a new pod.""#
				agent: {
					tokenSecret: #"string | required=true pattern="\#(W.agentSecret)" description="The Secret in \#(C.agentNamespace) that holds this build's agent token under \#(W.agentKey), which the template writes.""#
					initScript:  #"string | required=true description="The Coder agent's init script for this build, coder_agent.main.init_script, which holds no token.""#
				}
			}
		}
		resources: [
			// The build's agent token, which the template writes in the
			// agents' namespace, and its copy in the workspace's, which the
			// pod mounts.
			{
				id: "agentToken"
				externalRef: {
					apiVersion: "v1"
					kind:       "Secret"
					metadata: {
						name:      "${schema.spec.agent.tokenSecret}"
						namespace: C.agentNamespace
					}
				}
				readyWhen: ["${'\(W.agentKey)' in agentToken.?data.orValue({})}"]
			},
			{
				id: "agentSecret"
				template: {
					apiVersion: "v1"
					kind:       "Secret"
					metadata: {
						name:      "${schema.metadata.name}-agent"
						namespace: "${schema.metadata.namespace}"
						labels:    PodLabels
					}
					type: "Opaque"
					// KRO types a Secret's data as CEL bytes and writes none
					// into a template, so the copy is base64 again, as a
					// Secret's data holds it (components/project/persistence_layer.cue).
					data: (W.agentKey): "${dyn(base64.encode(agentToken.data['\(W.agentKey)']))}"
				}
			},
			{
				id: "home"
				template: {
					apiVersion: "v1"
					kind:       "PersistentVolumeClaim"
					metadata: {
						name:      "${schema.metadata.name}-home"
						namespace: "${schema.metadata.namespace}"
						labels:    PodLabels
					}
					spec: {
						accessModes: ["ReadWriteOnce"]
						resources: requests: storage: "${schema.spec.storage}"
					}
				}
			},
			{
				id: "networkPolicy"
				template: {
					apiVersion: "networking.k8s.io/v1"
					kind:       "NetworkPolicy"
					metadata: {
						name:      "${schema.metadata.name}"
						namespace: "${schema.metadata.namespace}"
						labels:    PodLabels
					}
					spec: {
						podSelector: matchLabels: SelectorLabels
						policyTypes: ["Ingress", "Egress"]
						ingress: []
						egress: [
							DNSEgress,
							// coderd, at the access URL, which resolves to
							// the ingress Gateway, whose address Cilium
							// translates to the gateway's pods before it
							// applies the policy; Keycloak too.
							{
								to: [GatewayPods]
								ports: [{protocol: "TCP", port: 443}]
							},
							// GitHub, PyPI, npm and the rest of the
							// internet, over HTTPS alone, and no private
							// address.
							InternetEgress,
						]
					}
				}
			},
			{
				id: "pod"
				includeWhen: ["${schema.spec.running}"]
				template: WorkspacePod
			},
		]
	}
}

// GatewayPods are the ingress Gateway's pods, as a NetworkPolicy peer;
// DNSEgress is the cluster's DNS, and InternetEgress the internet on 443 and
// no private address, as NetworkPolicy egress rules; APIServer is the API
// server's address and port; Provisioner is the provisioner's subject.
let GatewayPods = {
	namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
	podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
}
let DNSEgress = {
	to: [{
		namespaceSelector: matchLabels: "kubernetes.io/metadata.name": "kube-system"
		podSelector: matchLabels: "k8s-app":                           "kube-dns"
	}]
	ports: [{protocol: "UDP", port: 53}, {protocol: "TCP", port: 53}]
}
let InternetEgress = {
	to: [{ipBlock: {
		cidr: "0.0.0.0/0"
		except: ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"]
	}}]
	ports: [{protocol: "TCP", port: 443}]
}
let APIServer = Cluster.apiServer
let Provisioner = {
	kind:      "ServiceAccount"
	name:      C.provisioner.serviceAccount
	namespace: NS
}

// SelectorLabels select a workspace's pod, and PodLabels are on each of its
// children: the workspace and its owner.
let SelectorLabels = {"\(W.group)/workspace": "${schema.metadata.name}"}
let PodLabels = SelectorLabels & {
	"app.kubernetes.io/name": W.definition
	"\(W.group)/owner":       "${schema.spec.owner}"
}

// Home is the dev user's home, where the volume is mounted, Data the
// sidecars' directory on it, and CA where the setup container writes the trust
// bundle: the dev image's roots and the private root, for git, curl, Python
// and the Coder agent alike.
let Home = W.user.home
let Data = ".holos-workspace"
let CA = "/etc/holos/ca"
let CABundle = "\(CA)/ca-certificates.crt"
let PrivateCAMount = "/etc/holos/private-ca"

// SetupHome is where the setup container mounts the volume, so the image's
// own home, with its dotfiles, stays visible there to be copied, and
// AgentMount where the dev container mounts the agent token's Secret.
let SetupHome = "/mnt/home"
let AgentMount = "/etc/coder-agent"

// SetupScript runs in the dev image as the dev user before the rest start,
// with the volume at SetupHome as its HOME: it copies the image's dotfiles,
// such as ~/.zshrc, onto the volume where they are missing, so the volume
// does not hide them; makes the sidecars' directories, owned by dev and
// writable by the pod's group; writes the trust bundle; and clones the
// repository on the first start. A failed clone does not stop the workspace:
// the developer clones by hand.
let SetupScript = """
	set -eu
	cp -r --update=none "\(Home)/." "$HOME/"
	for d in postgres opensearch; do
	  mkdir -p "$HOME/\(Data)/$d"
	  chmod 2770 "$HOME/\(Data)/$d"
	done
	cat /etc/ssl/certs/ca-certificates.crt "\(PrivateCAMount)/\(PrivateCA.bundleKey)" > "\(CABundle)"
	if [ ! -d "$HOME/onyx/.git" ]; then
	  git clone --branch "$WORKSPACE_BRANCH" "$WORKSPACE_REPOSITORY" "$HOME/onyx" ||
	    echo "setup: the clone of $WORKSPACE_REPOSITORY failed; clone it by hand" >&2
	fi
	"""

// AsUser is a container security context as a user and group.
let AsUser = {
	uid: int
	gid: int | *uid
	out: Restricted & {
		runAsNonRoot: true
		runAsUser:    uid
		runAsGroup:   gid
	}
}

// WorkspacePod is the workspace's pod: on the workspace pool, out of the mesh
// (its NetworkPolicy is the boundary, and nothing calls it), with no
// ServiceAccount token, and every container unprivileged. The volume's group
// is the dev user's, which every container has as a supplementary group, so
// OpenSearch, running as its image's own user, writes its directory too.
let WorkspacePod = {
	apiVersion: "v1"
	kind:       "Pod"
	metadata: {
		name:      "${schema.metadata.name}-${schema.spec.build}"
		namespace: "${schema.metadata.namespace}"
		labels: PodLabels & {"istio.io/dataplane-mode": "none"}
	}
	spec: {
		automountServiceAccountToken: false
		enableServiceLinks:           false
		nodeSelector:                 W.nodeSelector
		tolerations: [W.toleration]
		securityContext: {
			runAsNonRoot:        true
			fsGroup:             W.user.uid
			fsGroupChangePolicy: "OnRootMismatch"
			seccompProfile: type: "RuntimeDefault"
		}
		initContainers: [{
			name:  "setup"
			image: "${schema.spec.image}"
			command: ["bash", "-c", SetupScript]
			env: [
				{name: "HOME", value: SetupHome},
				{name: "WORKSPACE_REPOSITORY", value: "${schema.spec.repository}"},
				{name: "WORKSPACE_BRANCH", value: "${schema.spec.branch}"},
			]
			resources: {
				requests: {cpu: "100m", memory: "256Mi"}
				limits: memory: "1Gi"
			}
			securityContext: (AsUser & {uid: W.user.uid}).out
			volumeMounts: [
				{name: "home", mountPath: SetupHome},
				{name: "ca", mountPath: CA},
				{name: "private-ca", mountPath: PrivateCAMount, readOnly: true},
			]
		}]
		containers: [
			// The dev container runs the Coder agent, from the build's init
			// script, as the dev user, with Onyx's services on loopback.
			// No sudo: privilege escalation is off.
			{
				name:  "dev"
				image: "${schema.spec.image}"
				command: ["sh", "-c", "${schema.spec.agent.initScript}"]
				workingDir: Home
				env: [
					// The build's token, from the Secret KRO copies it
					// into, never the pod's spec.
					{name: "CODER_AGENT_TOKEN_FILE", value: "\(AgentMount)/\(W.agentKey)"},
					{name: "HOME", value: Home},
					{name: "USER", value: W.user.name},
					{name: "SHELL", value: "/bin/zsh"},
					{name: "SSL_CERT_FILE", value: CABundle},
					{name: "CURL_CA_BUNDLE", value: CABundle},
					{name: "GIT_SSL_CAINFO", value: CABundle},
					{name: "REQUESTS_CA_BUNDLE", value: CABundle},
					{name: "NODE_EXTRA_CA_CERTS", value: "\(PrivateCAMount)/\(PrivateCA.bundleKey)"},
					// Onyx's settings for the sidecars: its defaults
					// name 127.0.0.1 and PostgreSQL's password, and these
					// turn off TLS to OpenSearch and keep files in
					// PostgreSQL, since there is no object store.
					{name: "OPENSEARCH_USE_SSL", value: "false"},
					{name: "FILE_STORE_BACKEND", value: "postgres"},
					{name: "AUTH_TYPE", value: "basic"},
				]
				resources: {
					requests: {cpu: "1", memory: "6Gi"}
					limits: memory: "8Gi"
				}
				securityContext: (AsUser & {uid: W.user.uid}).out
				volumeMounts: [
					{name: "home", mountPath: Home},
					{name: "agent", mountPath: AgentMount, readOnly: true},
					{name: "ca", mountPath: CA, readOnly: true},
					{name: "private-ca", mountPath: PrivateCAMount, readOnly: true},
				]
			},
			// PostgreSQL 16, Onyx's database, on loopback with Onyx's default
			// password, its data on the volume. It runs as the dev user;
			// the image supports any user that owns its data directory.
			{
				name:  "postgres"
				image: C.images.postgres
				args: ["-c", "listen_addresses=127.0.0.1", "-c", "max_connections=250"]
				env: [
					{name: "POSTGRES_PASSWORD", value: "password"},
					{name: "PGDATA", value: "/var/lib/postgresql/data/pgdata"},
				]
				resources: {
					requests: {cpu: "250m", memory: "1Gi"}
					limits: memory: "2Gi"
				}
				securityContext: (AsUser & {uid: W.user.uid}).out
				volumeMounts: [{name: "home", mountPath: "/var/lib/postgresql/data", subPath: "\(Data)/postgres"}]
			},
			// Valkey, Onyx's cache and Celery broker, on loopback, keeping
			// nothing across a restart, as the image's valkey user.
			{
				name:  "valkey"
				image: C.images.valkey
				args: ["valkey-server", "--bind", "127.0.0.1", "--save", "", "--appendonly", "no"]
				resources: {
					requests: {cpu: "100m", memory: "256Mi"}
					limits: memory: "512Mi"
				}
				securityContext: (AsUser & {uid: 999, gid: 1000}).out
				volumeMounts: [{name: "valkey", mountPath: "/data"}]
			},
			// OpenSearch, Onyx's index, one node on loopback with its
			// security plugin off, its data on the volume, as the image's
			// own user. No memory lock and no mmap, which would need
			// vm.max_map_count on the node.
			{
				name:  "opensearch"
				image: C.images.opensearch
				args: [
					"opensearch",
					"-Ediscovery.type=single-node",
					"-Enetwork.host=127.0.0.1",
					"-Ebootstrap.memory_lock=false",
					"-Enode.store.allow_mmap=false",
				]
				env: [
					{name: "DISABLE_SECURITY_PLUGIN", value: "true"},
					{name: "DISABLE_INSTALL_DEMO_CONFIG", value: "true"},
					{name: "DISABLE_PERFORMANCE_ANALYZER_AGENT_CLI", value: "true"},
					{name: "OPENSEARCH_JAVA_OPTS", value: "-Xms2g -Xmx2g"},
				]
				resources: {
					requests: {cpu: "500m", memory: "3Gi"}
					limits: memory: "4Gi"
				}
				securityContext: (AsUser & {uid: 1000}).out
				volumeMounts: [{name: "home", mountPath: "/usr/share/opensearch/data", subPath: "\(Data)/opensearch"}]
			},
			// The model server, for embeddings on CPU, the fork's build with
			// its model in the image, on 127.0.0.1:9000, which Onyx's
			// default MODEL_SERVER_HOST and port name.
			{
				name:  "model"
				image: C.images.model
				env: [{name: "MODEL_SERVER_HOST", value: "127.0.0.1"}]
				resources: {
					requests: {cpu: "500m", memory: "3Gi"}
					limits: memory: "4Gi"
				}
				securityContext: (AsUser & {uid: 1001}).out
			},
		]
		volumes: [
			{name: "home", persistentVolumeClaim: claimName: "${home.metadata.name}"},
			{name: "agent", secret: {secretName: "${agentSecret.metadata.name}", defaultMode: 288}},
			{name: "ca", emptyDir: {}},
			{name: "valkey", emptyDir: {}},
			{name: "private-ca", configMap: name: PrivateCA.bundle},
		]
	}
}
