package holos

import (
	"encoding/yaml"
	"list"
	"strings"
)

// holos-api is the Holos API server (the Holos_API planning project,
// register-holos-api-as-a-deployment-provider-in-the-distro), from the
// private holos-run/holos-api, at https://holos-api.<ingressDomain>: one
// Deployment of its private image from the cluster's own Quay, serving
// ConnectRPC, gRPC, gRPC-Web and MCP on one plain port behind the ingress
// gateway, which terminates TLS, in the mesh namespace holos-api. It is a
// deployment provider of its own (HolosAPI, components/holos-api.cue) and
// depends on nothing of machines-api's: not its component, records, zone,
// clients or graphs (interview Q22).
//
// It renders, beside the server:
//
//   - the api.holos.run CRDs, the API's only storage, and the
//     ValidatingAdmissionPolicy that lets only holos-api, KRO, Argo CD for
//     the platform's Kinds and the garbage and namespace controllers write
//     them, with its binding; and the server's ServiceAccount, ClusterRole,
//     Role and bindings. All from config/ of holos-run/holos-api, vendored
//     unmodified in vendor/<commit>/ by vendor.sh for the commit the
//     cluster pins (holosAPI.config). The policy's variables are the
//     platform's own, written over the vendored ones (Writers, below).
//     e42ce5ce58581b2a32f017aa032ec96b56cfc72d's:
//
//	admission/writers.yaml                             sha256:21c0952a615ad3a651c2e9279c5b4b000556eebd95a3dc6cf980aba625999a3b
//	crd/api.holos.run_buckets.yaml                     sha256:689e2f1cd8f5c1e9d0d73d63f665c23f129aa61d2f732feb2b6df247e87b8d16
//	crd/api.holos.run_kinds.yaml                       sha256:68c06e5f40e36f81e0da68a1e21fbbf6d5a922118c8a2a844d3e104b58147684
//	crd/api.holos.run_layers.yaml                      sha256:73cfb11918d7c764e3cf75a06929bf1bc33683d050b0a96ec8da7807763ee771
//	crd/api.holos.run_organizations.yaml               sha256:78bd63145b4fab91debc0fc1886751b880b9f7f9226cf46c85bc5b133644436d
//	crd/api.holos.run_postgresinstances.yaml           sha256:2aa337418e9055ec5abdd1a0674a32ca8adbf1d1834c50a9abb6a6576e9b5c25
//	crd/api.holos.run_stacks.yaml                      sha256:f61146e31fa2c9c51a9b04c342f05c29cb22c267dfd249af881f9937929fa881
//	crd/api.holos.run_valkeyinstances.yaml             sha256:429bdbbea0ea714196324a7c5d80059495f76eb82d5b64e6795cee9c6e18822e
//	rbac/rbac.yaml                                     sha256:789b0e32973f0560320142530876fcfb4c6b15075116bca26f8217495cfd5635
//
//   - the API's viewer, editor and admin ClusterRoles on its virtual
//     subresources, <resource>/api in api.holos.run (HolosAPI.roles), which
//     each claim's roles hold in its namespace (components/project), and
//     admin in this namespace for the platform's owners, for organizations;
//   - the Keycloak clients, through holos-controller (HolosAPI.clients),
//     with the ReferenceGrant that lets them name the Instance: the login
//     and MCP clients, and the stacks' gate's where it is on (Gate);
//   - the ReferenceGrant that lets quay's holos-api Organization write the
//     pull robot's Secret here (HolosAPI.registry), the imagePullSecret.
//
// The provider's zone, *.stacks.<ingressDomain>, its listener and its
// wildcard certificate are the ingress-gateway's and private-ca's, from
// the provider's platform (IngressGateway.providerZones); its SPIFFE ID is
// on Substrate's router's allowed list (components/substrate); its zone's
// label and namespace are reserved claim names (Projects.reserved). Where
// stacks are on, the zone's wildcard goes to the actor plane (Stacks,
// below), beside each bucket endpoint's own host.

let HA = HolosAPI
let NS = HA.namespace
let Name = HA.server
let Labels = {"app.kubernetes.io/name": Name}

// Vendor is the pinned commit's vendored config/.
let Vendor = "vendor/\(HA.config)"
let CRDs = ["buckets", "kinds", "layers", "organizations", "postgresinstances", "stacks", "valkeyinstances"]

// CAMount is where the private root is, trust-manager's private-ca bundle
// (PrivateCA.bundle), which Keycloak's certificate chains to: the server
// fetches the issuer's discovery document and keys over it, by
// SSL_CERT_FILE, as Go reads it.
let CAMount = "/etc/private-ca"

// Writers are the variables of the writers' policy, the platform's names
// for the identities the vendored file assumes, so the policy follows the
// platform rather than the file's defaults: holos-api's namespace and
// ServiceAccount, KRO's (KRO.username), Argo CD's application controller,
// and the controllers of kube-controller-manager. The storage version
// migrator's name is the one Promotion.writers already admits. The rest of
// the policy, its validations and binding, is the vendored file's.
let Writers = [
	{name: "holosAPINamespace", expression: "'\(NS)'"},
	{name: "holosAPI", expression: "'system:serviceaccount:' + variables.holosAPINamespace + ':\(Name)'"},
	{name: "kro", expression: "'\(KRO.username)'"},
	{name: "argoCD", expression: "'\(ArgoCD.applicationController.user)'"},
	{name: "garbageCollector", expression: "'system:serviceaccount:kube-system:generic-garbage-collector'"},
	{name: "namespaceController", expression: "'system:serviceaccount:kube-system:namespace-controller'"},
	{name: "kubeControllerManager", expression: "'system:kube-controller-manager'"},
	{name: "storageVersionMigrator", expression: "'system:serviceaccount:kube-system:storage-version-migrator-controller'"},
	{name: "user", expression: "request.userInfo.username"},
	{name: "layerLabel", expression: "'api.holos.run/layer'"},
]

// Args are the server's flags (cmd/holos-api of holos-run/holos-api).
// --project-namespace-prefix is empty: a project's namespace is its claim's
// name. --public-url turns on MCP at /mcp and names the resource in its
// protected resource metadata.
let Args = list.Concat([[
	"--listen=:\(HA.port)",
	"--oidc-issuer=\(HA.oidc.issuer)",
	"--oidc-audience=\(HA.audience)",
	"--oidc-username-claim=\(HA.oidc.usernameClaim)",
	"--oidc-username-prefix=\(HA.oidc.usernamePrefix)",
	"--oidc-groups-claim=\(HA.oidc.groupsClaim)",
	"--oidc-groups-prefix=\(HA.oidc.groupsPrefix)",
	"--api-namespace=\(NS)",
	"--project-namespace-prefix=",
	"--public-url=\(HA.url)",
], [for G in list.SortStrings(HA.oidc.allowedGroups) {"--oidc-allowed-group=\(G)"}],
	// The major versions the data service graphs run (graphs.cue), which
	// the server holds a create to before it writes anything.
	[if HA.dataServices.enabled {"--postgres-version=\(HA.dataServices.postgres.majorVersion)"}],
	[if HA.dataServices.enabled {"--valkey-version=\(HA.dataServices.valkey.majorVersion)"}],
	Buckets.args,
	Actors.args,
	Layers.args,
	Stacks.args,
	Gate.args,
])

// Buckets is the server's bucket wiring (HolosAPI.buckets), where it is on;
// empty otherwise, and the server serves no new bucket.
//
//   - The volume substrate-api: the pod's own ServiceAccount token for
//     Substrate's Control API, for the ten minutes that are the shortest the
//     API server issues, which the kubelet rotates in place and the server
//     reads for each call; and the servicedns signer's live trust bundle,
//     which the Control API's certificate chains to.
//   - The volume router: the pod certificate from the pod identity signer,
//     which the server presents to Substrate's router, and the servicedns
//     signer's live trust bundle, which the router's certificate chains to.
//     A JSON patch of the Deployment, since the Kubernetes schema the CUE is
//     checked against has no podCertificate projection. The kubelet rotates
//     the certificate in place and the server reads both again.
//   - The flags of the Control API, the router, the RustFS image and the
//     bucket endpoint. Each actor takes the server's defaults for its CPU,
//     memory and data (--rustfs-cpu, --rustfs-memory, --rustfs-data-size).
//   - --worker-selector, the label of holos-api's own gVisor pool
//     (Substrate.holosAPIPool) on a cluster that runs one, else of the
//     platform's (Substrate.workerPool), which kagent's templates select
//     it by: the templates of every actor the server makes, a project's
//     RustFS, a layer's and a stack's, name it, so none lands on the
//     microVM pool of a cluster that runs one. There a durable directory
//     is a virtio-fs share, whose times Lucene reads back changed moments
//     after it takes its lock files: an onyx-data layer's OpenSearch never
//     elects itself cluster manager, and answers every write 503.
let Buckets = {
	let B = HA.buckets
	let Set = {
		args: [
			"--substrate-address=\(B.substrate.address)",
			"--substrate-ca-file=\(B.substrate.ca)",
			"--substrate-token-file=\(B.substrate.token)",
			"--router-address=\(B.router.address)",
			"--router-ca-file=\(B.router.ca)",
			"--router-credential-file=\(B.router.credential)",
			"--rustfs-image=\(B.image)",
			"--bucket-endpoint=\(B.endpoint)",
			"--worker-selector=\(Substrate.holosAPIPool.workerSelector)",
		]
		mounts: [
			{name: "substrate-api", mountPath: B.substrate.dir, readOnly: true},
			{name: "router", mountPath: B.router.dir, readOnly: true},
		]
		volumes: [{
			name: "substrate-api"
			projected: sources: [
				{serviceAccountToken: {
					audience:          Substrate.api.audience
					expirationSeconds: 600
					path:              B.substrate.tokenFile
				}},
				{clusterTrustBundle: {
					signerName: Substrate.signers.serviceDNS
					labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
					path: B.substrate.caFile
				}},
			]
		}]
		patches: [{
			target: {
				group:     "apps"
				kind:      "Deployment"
				name:      Name
				namespace: NS
			}
			patch: yaml.Marshal([{
				op:   "add"
				path: "/spec/template/spec/volumes/-"
				value: {
					name: "router"
					projected: sources: [
						{podCertificate: {
							signerName:           Substrate.signers.podIdentity
							keyType:              "ECDSAP256"
							credentialBundlePath: B.router.credentialFile
						}},
						{clusterTrustBundle: {
							signerName: Substrate.signers.serviceDNS
							labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
							path: B.router.caFile
						}},
					]
				}
			}])
		}]
	}
	let On = B.enabled
	args: [if On for X in Set.args {X}]
	mounts: [if On for X in Set.mounts {X}]
	volumes: [if On for X in Set.volumes {X}]
	patches: [if On for X in Set.patches {X}]
}

// Actors is the server's actor plane, the actors' egress and its credential
// provider (HolosAPI.actors), where they are on; empty otherwise.
//
//   - The actor plane on its own port, actors, with Substrate's actor JWT
//     issuer, whose certificate chains to the servicedns bundle the
//     Control API's volume already holds; the cluster's DNS domain, under
//     which the in-project names are; and the server's own pods' labels,
//     which each name's Service selects.
//   - The credential provider on its own port, credentials, its serving
//     certificate from the servicedns signer and the pod identity signer's
//     bundle, which the egress gateway's certificate chains to, in the
//     volume credentials, a JSON patch of the Deployment, as the router's
//     volume is; the gateway's SPIFFE ID; how long a policy settles; and
//     each credential the cluster holds, from its copy credential-<name>.
let Actors = {
	let A = HA.actors
	let C = A.credentials
	let Set = {
		args: list.Concat([[
			"--actor-listen=:\(A.port)",
			"--actor-issuer=\(A.issuer)",
			"--cluster-domain=\(A.clusterDomain)",
			"--pod-selector=\(A.podSelector)",
			"--reserved-service-prefix=\(A.reservedServicePrefix)",
			"--credentials-listen=:\(C.port)",
			"--credentials-credential-file=\(C.dir)/\(C.credentialFile)",
			"--credentials-client-ca-file=\(C.dir)/\(C.clientCAFile)",
			"--credentials-gateway-id=\(C.gatewayID)",
			"--credential-provider-name=\(C.provider)",
			"--credential-settle=\(C.settleSeconds)s",
		], [for N in C.held {
			let P = C.platformSecrets[N]
			"--credential=" + strings.Join(list.Concat([
				["name=\(N)", "host=\(P.host)", "header=\(P.header)"],
				[if P.prefix != "" {"prefix=\(P.prefix)"}],
				["secret=\((C.#Secret & {name: N}).out)", "key=\(P.key)"],
				["projects=" + strings.Join(list.SortStrings(C.projects[N]), ";")],
			]), ",")
		}]])
		ports: [
			{name: "actors", containerPort: A.port},
			{name: "credentials", containerPort: C.port},
		]
		mounts: [{name: "credentials", mountPath: C.dir, readOnly: true}]
		patches: [{
			target: {
				group:     "apps"
				kind:      "Deployment"
				name:      Name
				namespace: NS
			}
			patch: yaml.Marshal([{
				op:   "add"
				path: "/spec/template/spec/volumes/-"
				value: {
					name: "credentials"
					projected: sources: [
						{podCertificate: {
							signerName:           Substrate.signers.serviceDNS
							keyType:              "ECDSAP256"
							credentialBundlePath: C.credentialFile
						}},
						{clusterTrustBundle: {
							signerName: Substrate.signers.podIdentity
							labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
							path: C.clientCAFile
						}},
					]
				}
			}])
		}]
	}
	let On = A.enabled
	args: [if On for X in Set.args {X}]
	ports: [if On for X in Set.ports {X}]
	mounts: [if On for X in Set.mounts {X}]
	patches: [if On for X in Set.patches {X}]
}

// Layers is the server's layers (HolosAPI.layers), where they are on; empty
// otherwise, and the server serves no layer.
//
//   - --serve-layers, and the registries a layer's images may come from,
//     which cover every image of the platform's kinds (onyx.cue). Each
//     container takes the server's defaults when its kind gives no size
//     (--layer-default-cpu, --layer-default-memory), and one start of a
//     layer's actor waits at most --layer-start-timeout, the server's 15
//     minutes. Substrate's worker pods have one container, so the server
//     reads its log without --worker-log-container.
//   - The grant to read the worker pods' logs: holos-api's ClusterRole
//     holos-api-worker-logs (config/rbac), bound in the workers' namespace
//     alone by a RoleBinding, not a ClusterRoleBinding.
//   - The platform's layer kinds, in namespace (onyx.cue).
let Layers = {
	let L = HA.layers
	let On = L.enabled
	args: [if On {"--serve-layers"}, if On {"--layer-image-registry=" + strings.Join(L.registries, ",")}]
	resources: {
		if On {
			RoleBinding: (L.workerLogs.role): {
				metadata: namespace: L.workerLogs.namespace
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     L.workerLogs.role
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      Name
					namespace: NS
				}]
			}
			Kind: _OnyxKinds
		}
	}
}

// Stacks is the server's stacks (HolosAPI.stacks), where they are on; empty
// otherwise, and the server serves no stack.
//
//   - --serve-stacks and --stack-domain, the zone: a stack's URI is
//     https://<stack>-<project>.<zone>. Its images come from the layers'
//     registries (--layer-image-registry). The server claims each host
//     with a Lease in its namespace and keeps its finalizer on the Stack
//     records, which the vendored RBAC grants (config/rbac).
//   - An HTTPRoute of the zone's wildcard on the zone's listener to the
//     actor plane. Each bucket endpoint's exact host still goes to its own
//     route, which Gateway API prefers over the wildcard. The plane answers
//     a stack's host and the sign-in host with the gate where it is on
//     (Gate, below), and 404 otherwise.
//   - The platform's stack kinds, in namespace (onyx.cue), and the Claude
//     kinds, two layers and a stack, where they are on (claude.cue).
let Stacks = {
	let S = HA.stacks
	let On = S.enabled
	args: [if On {"--serve-stacks"}, if On {"--stack-domain=\(S.domain)"}]
	resources: {
		if On {
			HTTPRoute: (S.route): {
				metadata: namespace: NS
				spec: {
					parentRefs: [{
						group:       "gateway.networking.k8s.io"
						kind:        "Gateway"
						namespace:   IngressGateway.namespace
						name:        IngressGateway.name
						sectionName: HA.zone.listener
					}]
					hostnames: [HA.zone.wildcard]
					rules: [{backendRefs: [{name: HA.actors.service, port: 80}]}]
				}
			}
			Kind: _OnyxStackKinds
			// The platform's Claude kinds, graph-backed, where they are on
			// (HolosAPI.claude, claude.cue).
			if HA.claude.enabled {
				Kind: _ClaudeKinds
			}

			// No per-actor name of the shim reaches holos-api's actors
			// (HolosAPI.shim). A DENY is checked before every ALLOW.
			if AteGateway.servesClaims {
				AuthorizationPolicy: (HA.shim.policy): {
					metadata: namespace: AteGateway.namespace
					spec: {
						targetRefs: [{
							group: "gateway.networking.k8s.io"
							kind:  "Gateway"
							name:  AteGateway.name
						}]
						action: "DENY"
						rules: [{to: [{operation: hosts: HA.shim.hosts}]}]
					}
				}
			}
		}
	}
}

// Gate is the stacks' request path (HolosAPI.gate), where it is on; empty
// otherwise.
//
//   - The flags: the gate's client, the file of its secret, the sign-in
//     host's label and the idle and wake timeouts. The gate signs people in
//     with the first --oidc-issuer, the realm, and reads a caller with the
//     API's own claims, prefixes and allowed groups.
//   - The client's Secret, which holos-controller writes here once the
//     Client is reconciled, mounted read-only and optional, so the pod
//     starts before it exists; the kubelet adds the key once it does.
//   - The session keys, a Secret the platform generates once here
//     (#GeneratedSecret), mounted the same way.
//   - The Client itself (HolosAPI.gate), with the clients' ReferenceGrant
//     to the Instance (below).
let Gate = {
	let G = HA.gate
	let On = G.enabled
	args: [if On for X in [
		"--gate-client-id=\(G.client)",
		"--gate-client-secret-file=\(G.dir)/\(G.secret.key)",
		"--gate-session-keys-dir=\(G.sessionKeys.dir)",
		"--gate-signin-label=\(G.signinLabel)",
		"--idle-timeout=\(G.idleTimeout)",
		"--wake-timeout=\(G.wakeTimeout)",
	] {X}]
	mounts: [if On for X in [
		{name: "gate-client", mountPath: G.dir, readOnly: true},
		{name: "gate-session-keys", mountPath: G.sessionKeys.dir, readOnly: true},
	] {X}]
	volumes: [if On for X in [{
		name: "gate-client"
		secret: {
			secretName: G.secret.name
			optional:   true
			items: [{key: G.secret.key, path: G.secret.key}]
		}
	}, {
		name: "gate-session-keys"
		secret: {
			secretName: G.sessionKeys.name
			optional:   true
			items: [for K in G.sessionKeys.keys {key: K, path: K}]
		}
	}] {X}]
	resources: {
		if On {
			(#GeneratedSecret & {
				name:      G.sessionKeys.name
				namespace: NS
				generator: spec: {length: 64, secretKeys: G.sessionKeys.keys}
			}).resources
			Client: (G.client): {
				metadata: namespace: NS
				spec: {
					clientId:                 G.client
					type:                     "confidential"
					description:              "The sign-in gate of holos-api's stacks at *.\(HA.zone.domain)"
					instanceRef:              PlatformController.instance
					standardFlow:             true
					redirectUris: [G.callback]
					deviceAuthorizationGrant: false
					accessTokenLifespan:      G.lifespan
					fullScopeAllowed:         false
					ownAudience:              true
					secretRef: {
						name: G.secret.name
						key:  G.secret.key
					}
				}
			}
		}
	}
}

// Rules are the API's roles, by rank, each the one below it and more.
let Read = [for R in HA.resources.read {"\(R)/api"}]
let Rules = {
	viewer: [{apiGroups: [HA.group], resources: Read, verbs: ["get", "list"]}]
	editor: list.Concat([viewer, [{
		apiGroups: [HA.group]
		resources: [for R in HA.resources.write {"\(R)/api"}]
		verbs: ["create", "update", "delete"]
	}]])
	admin: list.Concat([editor, [{
		apiGroups: [HA.group]
		resources: [for R in HA.resources.admin {"\(R)/api"}]
		verbs: ["create", "update", "delete"]
	}]])
}

// The tasks, only where the cluster's pin enables holos-api: nowhere
// else does the cluster name the component (clusters.cue), and elsewhere
// the TaskSet has no tasks.
holos: spec: tasks: {if HA.enabled {(#FileTasks & {
	files: list.Concat([
		[for C in CRDs {"\(Vendor)/crd/api.holos.run_\(C).yaml"}],
		["\(Vendor)/admission/writers.yaml", "\(Vendor)/rbac/rbac.yaml"],
	])

	patches: list.Concat([[
		// Argo CD does not prune the CRDs: deleting one deletes every
		// record of its kind, which is the API's only storage.
		{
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
		},
		{
			target: {
				group: "admissionregistration.k8s.io"
				kind:  "ValidatingAdmissionPolicy"
				name:  "api-holos-run-writers"
			}
			patch: yaml.Marshal([{op: "replace", path: "/spec/variables", value: Writers}])
		},
	], Buckets.patches, Actors.patches])

	resources: {
		// The data service graphs and their guard, where the pin names
		// their images (graphs.cue).
		_GraphResources

		// In the mesh: the ingress gateway reaches the server over HBONE.
		// The shared HTTPS listener admits its route by the platform label
		// (IngressGateway.routes); the zone's listener admits this namespace
		// by its name. Substrate's API admits its pods by the access label,
		// for the stacks' actors.
		Namespace: (NS): metadata: labels: Istio.ambient & IngressGateway.routes & {
			if Takes.substrate {Substrate.api.access}
		}

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica for now: the server keeps nothing in memory
				// but its caches, and later items add the leases of the
				// request path.
				replicas: 1
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: true
						// The pull robot's credential (HolosAPI.registry).
						imagePullSecrets: [{name: HA.registry.pullSecret}]
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: HA.image
							args:  Args
							env: [{name: "SSL_CERT_FILE", value: "\(CAMount)/\(PrivateCA.bundleKey)"}]
							ports: list.Concat([[{name: "http", containerPort: HA.port}], Actors.ports])
							volumeMounts: list.Concat([[{name: "private-ca", mountPath: CAMount, readOnly: true}], Buckets.mounts, Actors.mounts, Gate.mounts])
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/healthz"
								port: "http"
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
						volumes: list.Concat([[{name: "private-ca", configMap: name: PrivateCA.bundle}], Buckets.volumes, Gate.volumes])
					}
				}
			}
		}

		// h2c, so the gateway speaks HTTP/2 to the server, as gRPC needs;
		// Connect and gRPC-Web work over either.
		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: [{name: "http", port: HA.port, targetPort: "http", appProtocol: "kubernetes.io/h2c"}]
			}
		}

		// Every path goes to the server: the services, /mcp, its protected
		// resource metadata and /healthz.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [HA.host]
				rules: [{backendRefs: [{name: Name, port: HA.port}]}]
			}
		}

		if HA.actors.enabled {
			_ActorResources
		}

		Layers.resources
		Stacks.resources
		Gate.resources

		for RANK, NAME in HA.roles {
			ClusterRole: (NAME): rules: Rules[RANK]
		}

		// The platform's owners are the API's admins in its own namespace,
		// where organizations are checked.
		RoleBinding: "\(Name)-platform-owners": {
			metadata: namespace: NS
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     HA.roles.admin
			}
			subjects: [{
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Group"
				name: (PlatformAuthenticator.#Group & {claim: Keycloak.groups.owners.path}).out
			}]
		}

		// The pull robot's Secret, which quay's Organization writes here
		// (#RobotGrant, components/promotion.cue).
		ReferenceGrant: (HA.registry.pullSecret): (#RobotGrant & {secret: {namespace: NS, name: HA.registry.pullSecret}}).grant

		// The clients name the Instance in keycloak, which holos-controller
		// allows only with a ReferenceGrant there.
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

		// holos api login: the device grant alone. Each client adds the
		// API's audience with spec.audiences, not ownAudience, and leaves
		// spec.adopt unset, so a client of the name made by hand is a
		// Conflict and never seized.
		Client: (HA.clients.login): {
			metadata: namespace: NS
			spec: {
				clientId:                 HA.clients.login
				type:                     "public"
				description:              "holos api login: a person's sign-in to the Holos API"
				instanceRef:              PlatformController.instance
				standardFlow:             false
				deviceAuthorizationGrant: true
				accessTokenLifespan:      HA.clients.lifespan
				fullScopeAllowed:         false
				audiences: [HA.audience]
			}
		}

		// The pre-registered MCP client: the authorization code flow to a
		// loopback redirect. No dynamic client registration.
		Client: (HA.clients.mcp): {
			metadata: namespace: NS
			spec: {
				clientId:                 HA.clients.mcp
				type:                     "public"
				description:              "MCP clients' sign-in to the Holos API at \(strings.TrimPrefix(HA.url, "https://"))/mcp"
				instanceRef:              PlatformController.instance
				standardFlow:             true
				redirectUris:             HA.clients.mcpRedirects
				deviceAuthorizationGrant: false
				accessTokenLifespan:      HA.clients.lifespan
				fullScopeAllowed:         false
				audiences: [HA.audience]
			}
		}
	}
}).tasks
}}

// _ActorResources are the actor plane's and the credential provider's
// objects (HolosAPI.actors), where they are on:
//
//   - The plane's Service, port 80 to the actors port, which the bucket
//     endpoints' routes send to. The in-project names' Services are the
//     server's own, made as it makes the actors, not rendered here.
//   - An HTTPRoute on the zone's listener for each opted-in claim's bucket
//     endpoint, s3-<claim>.<zone>, to the plane, which forwards it to the
//     claim's RustFS. One host for each claim, not the zone's wildcard,
//     which the stacks' own route takes (Stacks).
//   - The credential provider's Service, gRPC on its port, whose name is
//     the egress gateway's --credential-provider-server-name and is in the
//     servicedns certificate, which names the Services that select the pod.
//   - For each credential the cluster holds, a copy of the platform secret
//     in this namespace, credential-<name>, by an ExternalSecret through a
//     store that may read those platform secrets alone. Until the platform
//     secret is written the copy reports an error, and the credential
//     provider answers NOT_FOUND, which the gateway turns into a 403.
_ActorResources: {
	let A = HA.actors
	let C = A.credentials
	Service: (A.service): {
		metadata: namespace: NS
		spec: {
			selector: Labels
			ports: [{name: "http", port: 80, targetPort: "actors"}]
		}
	}
	for CLAIM in A.claims {
		let Host = strings.Replace(HA.buckets.endpoint, "{project}", CLAIM, 1)
		HTTPRoute: "s3-\(CLAIM)": {
			metadata: namespace: NS
			spec: {
				parentRefs: [{
					group:       "gateway.networking.k8s.io"
					kind:        "Gateway"
					namespace:   IngressGateway.namespace
					name:        IngressGateway.name
					sectionName: HA.zone.listener
				}]
				hostnames: [strings.TrimPrefix(Host, "https://")]
				rules: [{backendRefs: [{name: A.service, port: 80}]}]
			}
		}
	}
	Service: (C.service): {
		metadata: namespace: NS
		spec: {
			selector: Labels
			ports: [{name: "credentials", port: C.port, targetPort: "credentials", appProtocol: "grpc"}]
		}
	}
	if len(C.held) > 0 {
		(#ScopedSecretStore & {
			name:      C.store
			namespace: NS
			secrets:   C.held
		}).resources
	}
	for N in C.held {
		ExternalSecret: ((C.#Secret & {name: N}).out): {
			metadata: namespace: NS
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: C.store}
				target: creationPolicy: "Owner"
				data: [{secretKey: C.platformSecrets[N].key, remoteRef: {key: N, property: C.platformSecrets[N].key}}]
			}
		}
	}
}
