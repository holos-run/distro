package holos

import (
	"encoding/json"
	"strings"
)

// render-worker is the render worker on the build cluster (RenderWorker,
// components/render-worker.cue): its namespace, its Temporal identity and
// token, the targets' roots, the promote worker's Deployment, the template
// of its render Jobs, and what each may reach.
let R = RenderWorker
let NS = R.namespace
let TC = R.temporal
let P = R.promote
let J = R.render
let H = R.hook
let HNS = H.namespace
let HTC = H.temporal
let G = P.github

// Platform is the management namespace, where the GitHub App's Secret is and
// the promote worker's token is minted.
let Platform = SecretsManager.platform.namespace

// Labels mark everything here as the worker's.
let Labels = {"app.kubernetes.io/part-of": "render-worker"}

// Mounts are where the worker and a render find what they are given.
let Mount = {
	temporal: "/etc/render-worker/temporal"
	roots:    "/etc/render-worker/roots"
	registry: "/etc/render-worker/registry"
	key:      "/etc/render-worker/key"
	job:      "/etc/render-worker/job"
	cache:    "/var/cache/render-worker"
	home:     "/home/worker"
	work:     "/var/cache/render-worker/work"
	hook:     "/etc/render-hook/github"
	github:   "/etc/render-worker/github"
	// A target with a site: the render Job's clone of it, the deploy key
	// and GitHub's host keys, the promote worker's clones, and the hook's
	// site secrets, each under the Secret's name.
	site:       "/var/cache/render-worker/site"
	siteKey:    "/etc/render-worker/site-key"
	knownHosts: "/etc/render-worker/known-hosts"
	siteClones: "/var/cache/render-worker/sites"
	hookSites:  "/etc/render-hook/sites"
}

// Sites is whether any target renders with a site directory, with an image
// that reads one.
let Sites = len(R.renderSites) > 0

// SiteEnv is where the deploy key and the host keys are.
let SiteEnv = [
	{name: "RENDER_WORKER_SITE_KEY", value: "\(Mount.siteKey)/\(R.site.key.key)"},
	{name: "RENDER_WORKER_KNOWN_HOSTS", value: "\(Mount.knownHosts)/known_hosts"},
]

// SiteVolumes are the deploy key, which only a container that reads the
// site mounts, and GitHub's host keys. The key is optional, so a pod starts
// before a platform owner made it: the promote worker reads it for each step
// that reads the site, so it serves every target meanwhile, and only a site
// target's steps fail, naming the missing key; a render Job's site container
// fails the same way.
let SiteVolumes = [
	{name: "site-key", secret: {
		secretName:  R.site.key.name
		defaultMode: 0o440
		optional:    true
		items: [{key: R.site.key.key, path: R.site.key.key}]
	}},
	{name: "known-hosts", configMap: name: R.site.knownHosts},
]

let SiteMounts = [
	{name: "site-key", mountPath: Mount.siteKey, readOnly: true},
	{name: "known-hosts", mountPath: Mount.knownHosts, readOnly: true},
]

// RootsVolume is the targets' roots and this cluster's.
let RootsVolume = {name: "roots", projected: sources: [
	{configMap: name: R.roots},
	{configMap: {
		name: PrivateCA.bundle
		items: [{key: PrivateCA.bundleKey, path: "\(Cluster.name).crt"}]
	}},
]}

// RegistryVolume projects robots' Secrets as
// <robot>/.dockerconfigjson, 0440: root's, with the pod's fsGroup, which
// the worker runs as, so the worker reads them and nothing else may.
#RegistryVolume: {
	robots: [...string]
	out: {name: "registry", projected: {
		defaultMode: 0o440
		sources: [for S in robots {secret: {
			name: S
			items: [{key: ".dockerconfigjson", path: "\(S)/.dockerconfigjson"}]
		}}]
	}}
}

let PodSecurity = {
	runAsNonRoot: true
	runAsUser:    65532
	runAsGroup:   65532
	fsGroup:      65532
	seccompProfile: type: "RuntimeDefault"
}

let ContainerSecurity = {
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
}

// Apart keeps a pod off the nodes of the pods app names: a render never
// shares a node, and so a kernel, with the promote worker, which holds the
// key.
#Apart: {
	A=app: string
	out: podAntiAffinity: requiredDuringSchedulingIgnoredDuringExecution: [{
		labelSelector: matchLabels: {app: A}
		topologyKey: "kubernetes.io/hostname"
	}]
}

// Spread has the scheduler prefer the node with the fewest pods of app: up
// to four renders run at once, and a node with all of them has no CPU or
// memory left for anything else on it. A preference and not a rule, since a
// cluster can have fewer free nodes than renders, and the promote worker's
// node counts as one a render could go to.
#Spread: {
	A=app: string
	out: [{
		maxSkew:           1
		topologyKey:       "kubernetes.io/hostname"
		whenUnsatisfiable: "ScheduleAnyway"
		labelSelector: matchLabels: {app: A}
	}]
}

// RenderJob is the template of a render Job. The worker sets its name and
// labels, and its container's args: render --cluster <c> --commit <sha>,
// and --site-commit <sha> for a target with a site. For such a target the
// init container site clones the site first, the only container that
// mounts the deploy key, and the worker sets its args, clone-site --site
// <url> --commit <sha>; for a render with no site, the worker drops it and
// the key's volume.
let RenderJob = {
	apiVersion: "batch/v1"
	kind:       "Job"
	metadata: labels: Labels & {app: J.name}
	spec: {
		backoffLimit:            0
		activeDeadlineSeconds:   J.deadline
		ttlSecondsAfterFinished: 3600
		template: {
			metadata: labels: Labels & {app: J.name}
			spec: {
				serviceAccountName:           J.name
				automountServiceAccountToken: false
				enableServiceLinks:           false
				restartPolicy:                "Never"
				securityContext:              PodSecurity
				affinity: (#Apart & {app: P.name}).out
				topologySpreadConstraints: (#Spread & {app: J.name}).out
				if Sites {
					initContainers: [{
						name:  "site"
						image: R.image
						args: ["clone-site"]
						env: [
							{name: "RENDER_WORKER_SITE_DIR", value: Mount.site},
							// Its copy of the key goes to a volume of its
							// own, in memory, never the render's /tmp.
							{name: "TMPDIR", value: "/tmp"},
							for E in SiteEnv {E},
						]
						resources: {
							requests: {cpu: "100m", memory: "128Mi"}
							limits: memory: "512Mi"
						}
						securityContext:          ContainerSecurity
						terminationMessagePolicy: "File"
						volumeMounts: [
							{name: "site", mountPath: Mount.site},
							{name: "site-tmp", mountPath: "/tmp"},
							for M in SiteMounts {M},
						]
					}]
				}
				containers: [{
					name:  "render"
					image: R.image
					args: ["render"]
					env: [
						{name: "RENDER_WORKER_SOURCE", value: R.source},
						{name: "RENDER_WORKER_WORKSPACE", value: Mount.work},
						{name: "RENDER_WORKER_REGISTRY", value: Mount.registry},
						{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(Mount.roots)"},
						if Sites {{name: "RENDER_WORKER_SITE_DIR", value: Mount.site}},
					]
					resources:                J.resources
					securityContext:          ContainerSecurity
					terminationMessagePolicy: "File"
					volumeMounts: [
						{name: "roots", mountPath: Mount.roots, readOnly: true},
						{name: "registry", mountPath: Mount.registry, readOnly: true},
						{name: "work", mountPath: Mount.work},
						{name: "tmp", mountPath: "/tmp"},
						if Sites {{name: "site", mountPath: Mount.site}},
					]
				}]
				volumes: [
					RootsVolume,
					(#RegistryVolume & {robots: J.robots}).out,
					{name: "work", emptyDir: sizeLimit: "10Gi"},
					{name: "tmp", emptyDir: sizeLimit: "4Gi"},
					if Sites {{name: "site", emptyDir: sizeLimit: "1Gi"}},
					if Sites {{name: "site-tmp", emptyDir: {medium: "Memory", sizeLimit: "16Mi"}}},
					if Sites for V in SiteVolumes {V},
				]
			}
		}
	}
}

// #Egress is a pod's CiliumNetworkPolicy: DNS through Cilium's proxy, so
// the names below resolve to what the pod may reach, then each name on
// 443, and whatever else the pod reaches by identity.
#Egress: {
	A=app: string
	names: [...string]
	// sshNames are names it reaches on 22, for git over ssh.
	sshNames: [...string]
	also: [...]
	out: {
		apiVersion: "cilium.io/v2"
		kind:       "CiliumNetworkPolicy"
		metadata: {
			name:      "\(A)-egress"
			namespace: NS
			labels:    Labels
		}
		spec: {
			endpointSelector: matchLabels: {app: A}
			egress: [
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace": "kube-system"
						"k8s-app":                         "kube-dns"
					}}]
					toPorts: [{
						ports: [{port: "53", protocol: "UDP"}, {port: "53", protocol: "TCP"}]
						rules: dns: [{matchPattern: "*"}]
					}]
				},
				{
					toFQDNs: [for N in names {matchName: N}]
					toPorts: [{ports: [{port: "443", protocol: "TCP"}]}]
				},
				if len(sshNames) > 0 {
					toFQDNs: [for N in sshNames {matchName: N}]
					toPorts: [{ports: [{port: "22", protocol: "TCP"}]}]
				},
				for E in also {E},
			]
		}
	}
}

holos: spec: tasks: {if R.image != _|_ {(#ResourcesTasks & {resources: {
	// Restricted, outside the mesh: the worker serves nothing, and reaches
	// Temporal's frontend, GitHub, Go's module proxy and each target's
	// Quay at their public names. Argo CD neither prunes nor deletes it:
	// the tokens and the key in it are not in git.
	Namespace: (NS): metadata: {
		labels: Labels & {"pod-security.kubernetes.io/enforce": "restricted"}
		annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
	}

	// Nothing reaches the worker's pods; they reach out alone, to what the
	// egress policies below allow.
	NetworkPolicy: "default-deny-ingress": {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		spec: {
			podSelector: {}
			policyTypes: ["Ingress"]
		}
	}

	CiliumNetworkPolicy: {
		// The promote worker: its names, Temporal's frontend through the
		// ingress gateway, which it dials at temporal-grpc's name, and,
		// where a target is the cluster itself, its own Quay there too, by
		// those TLS server names alone, and the Kubernetes API, for the
		// render Jobs.
		"\(P.name)-egress": (#Egress & {
			app:      P.name
			names:    R.egress.promote
			sshNames: R.egress.sshNames
			also: [
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace":        IngressGateway.namespace
						"gateway.networking.k8s.io/gateway-name": IngressGateway.name
					}}]
					toPorts: [{
						ports: [{port: "443", protocol: "TCP"}]
						serverNames: [IngressGateway.hosts["temporal-grpc"], if R.registries[Cluster.name] != _|_ {R.registries[Cluster.name]}]
					}]
				},
				{toEntities: ["kube-apiserver"]},
			]
		}).out
		// A render Job's pod: its names, and, where a target is the
		// cluster itself, its own Quay through the ingress gateway, by the
		// TLS server name alone. Cilium sends a connection to the gateway's
		// load balancer address from inside the cluster to the gateway's
		// pods, so a name's rule, which matches addresses outside the
		// cluster, does not admit it: the promote worker reaches the
		// gateway by identity for the same reason.
		"\(J.name)-egress": (#Egress & {
			app:      J.name
			names:    R.egress.render
			sshNames: R.egress.sshNames
			also: [if R.registries[Cluster.name] != _|_ {
				toEndpoints: [{matchLabels: {
					"k8s:io.kubernetes.pod.namespace":        IngressGateway.namespace
					"gateway.networking.k8s.io/gateway-name": IngressGateway.name
				}}]
				toPorts: [{
					ports: [{port: "443", protocol: "TCP"}]
					serverNames: [R.registries[Cluster.name]]
				}]
			}]
		}).out
	}

	// The Temporal identity and its token (#WorkerIdentity), which name
	// the Instance in keycloak: a cross-namespace reference the controller
	// allows only with this grant there.
	(#WorkerIdentity & {
		claim:       TC
		namespace:   NS
		labels:      Labels
		description: "The render worker's Temporal workers"
	}).resources
	ReferenceGrant: (NS): {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: {
			namespace: PlatformController.instance.namespace
			labels:    Labels
			annotations: "argocd.argoproj.io/sync-wave": "-1"
		}
		spec: {
			from: [for K in ["Client", "Group", "GroupMembership", "GroupAttribute"] {
				group:     "keycloak.holos.run"
				kind:      K
				namespace: NS
			}]
			to: [{
				group: "keycloak.holos.run"
				kind:  "Instance"
				name:  PlatformController.instance.name
			}]
		}
	}

	// The push webhook's receiver (RenderWorker.hook), in a namespace of its
	// own: restricted, outside the mesh, on the ingress gateway's https
	// listener, which admits its route by the namespace's label. Argo CD
	// neither prunes nor deletes it: the webhook's secret in it is not in
	// git.
	Namespace: (HNS): metadata: {
		labels: Labels & IngressGateway.routes & {"pod-security.kubernetes.io/enforce": "restricted"}
		annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
	}

	// Only the ingress gateway reaches the hook, on its port.
	NetworkPolicy: "\(H.name)-ingress": {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		spec: {
			podSelector: {}
			policyTypes: ["Ingress"]
			ingress: [{
				from: [{
					namespaceSelector: matchLabels: "kubernetes.io/metadata.name":      IngressGateway.namespace
					podSelector: matchLabels: "gateway.networking.k8s.io/gateway-name": IngressGateway.name
				}]
				ports: [{port: H.port, protocol: "TCP"}]
			}]
		}
	}

	// The hook reaches DNS and Temporal's frontend through the ingress
	// gateway, by its TLS server name, and nothing else: Cilium's proxy
	// refuses a ClientHello for any other of the gateway's names.
	CiliumNetworkPolicy: "\(H.name)-egress": {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		spec: {
			endpointSelector: matchLabels: app: H.name
			egress: [
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace": "kube-system"
						"k8s-app":                         "kube-dns"
					}}]
					toPorts: [{
						ports: [{port: "53", protocol: "UDP"}, {port: "53", protocol: "TCP"}]
						rules: dns: [{matchPattern: "*"}]
					}]
				},
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace":        IngressGateway.namespace
						"gateway.networking.k8s.io/gateway-name": IngressGateway.name
					}}]
					toPorts: [{
						ports: [{port: "443", protocol: "TCP"}]
						serverNames: [Temporal.frontend.host]
					}]
				},
			]
		}
	}

	// The hook's Temporal identity, its own (#WorkerIdentity with the
	// hook's client, group and write role alone), and the grant that lets
	// its Client, Group and their kin name the Instance in keycloak.
	(#WorkerIdentity & {
		claim:       HTC
		namespace:   HNS
		labels:      Labels
		description: "The render worker's push webhook"
	}).resources
	ReferenceGrant: (HNS): {
		apiVersion: "security.holos.run/v1alpha1"
		metadata: {
			namespace: PlatformController.instance.namespace
			labels:    Labels
			annotations: "argocd.argoproj.io/sync-wave": "-1"
		}
		spec: {
			from: [for K in ["Client", "Group", "GroupMembership", "GroupAttribute"] {
				group:     "keycloak.holos.run"
				kind:      K
				namespace: HNS
			}]
			to: [{
				group: "keycloak.holos.run"
				kind:  "Instance"
				name:  PlatformController.instance.name
			}]
		}
	}

	ServiceAccount: (H.name): {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		automountServiceAccountToken: false
	}

	Service: (H.name): {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		spec: {
			selector: app: H.name
			ports: [{name: "http", port: 80, targetPort: H.port, protocol: "TCP"}]
		}
	}

	// GitHub's deliveries reach it at its host on the https listener.
	HTTPRoute: (H.name): {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		spec: {
			parentRefs: [IngressGateway.parentRef]
			hostnames: [H.host]
			rules: [{backendRefs: [{name: H.name, port: 80}]}]
		}
	}

	Deployment: (H.name): {
		metadata: {
			namespace: HNS
			labels:    Labels
		}
		spec: {
			// One replica: it remembers the deliveries it handled in memory.
			replicas: 1
			strategy: type: "Recreate"
			selector: matchLabels: app: H.name
			template: {
				metadata: labels: Labels & {app: H.name}
				spec: {
					serviceAccountName:           H.name
					automountServiceAccountToken: false
					enableServiceLinks:           false
					securityContext:              PodSecurity
					containers: [{
						name:  "hook"
						image: R.image
						args: ["hook"]
						env: [
							{name: "TEMPORAL_ADDRESS", value: HTC.address},
							{name: "TEMPORAL_NAMESPACE", value: HTC.namespace},
							{name: "TEMPORAL_TOKEN_FILE", value: "\(Mount.temporal)/\(HTC.token.key)"},
							{name: "TEMPORAL_CA_FILE", value: "\(Mount.temporal)/\(HTC.token.caKey)"},
							{name: "RENDER_HOOK_SECRET_FILE", value: "\(Mount.hook)/\(H.secret.key)"},
							{name: "RENDER_HOOK_REPOSITORY", value: H.repository},
							{name: "RENDER_HOOK_CLUSTERS", value: strings.Join(R.targets, ",")},
							if len(H.sites) > 0 {{name: "RENDER_HOOK_SITES", value: json.Marshal([for S in H.sites {
								repository: S.repository
								secretFile: "\(Mount.hookSites)/\(S.secret.name)/\(S.secret.key)"
								clusters:   S.clusters
							}])
							}},
							{name: "RENDER_HOOK_ADDRESS", value: ":\(H.port)"},
						]
						ports: [{name: "http", containerPort: H.port, protocol: "TCP"}]
						readinessProbe: httpGet: {path: "/healthz", port: H.port}
						livenessProbe: httpGet: {path: "/healthz", port: H.port}
						resources:       H.resources
						securityContext: ContainerSecurity
						volumeMounts: [
							{name: "temporal", mountPath: Mount.temporal, readOnly: true},
							{name: "hook", mountPath: Mount.hook, readOnly: true},
							for S in H.sites {{name: S.secret.name, mountPath: "\(Mount.hookSites)/\(S.secret.name)", readOnly: true}},
						]
					}]
					volumes: [
						{name: "temporal", secret: {secretName: HTC.token.secret, defaultMode: 0o440}},
						{name: "hook", secret: {
							secretName:  H.secret.name
							defaultMode: 0o440
							items: [{key: H.secret.key, path: H.secret.key}]
						}},
						// A site's webhook secret, optional, so the hook
						// starts before a platform owner made it, and the
						// distro's pushes go on; the hook says it is missing.
						for S in H.sites {{name: S.secret.name, secret: {
							secretName:  S.secret.name
							defaultMode: 0o440
							optional:    true
							items: [{key: S.secret.key, path: S.secret.key}]
						}}},
					]
				}
			}
		}
	}

	// The targets' private roots, beside the cluster's own, which the
	// roots volume projects from trust-manager's bundle under the cluster's
	// name: a target that is the cluster itself is left out here, so the
	// two sources never name the same file.
	ConfigMap: (R.roots): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		data: {for T in R.targets if T != Cluster.name {"\(T).crt": ClusterRoots[T]}}
	}

	// GitHub's SSH host keys, which ssh checks github.com against alone.
	if Sites {
		ConfigMap: (R.site.knownHosts): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			data: known_hosts: strings.Join(R.site.githubHostKeys, "\n") + "\n"
		}
	}

	// The render Job's template, which the promote worker reads.
	ConfigMap: (R.job): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		data: "job.json": json.Marshal(RenderJob)
	}

	// A render Job's pod runs as its own service account, with no token.
	ServiceAccount: (J.name): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		automountServiceAccountToken: false
	}

	// The promote worker's service account starts, reads and deletes the
	// render Jobs, and reads their pods' termination messages, in its own
	// namespace alone.
	ServiceAccount: (P.name): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		automountServiceAccountToken: false
	}
	Role: (P.name): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		rules: [
			{apiGroups: ["batch"], resources: ["jobs"], verbs: ["create", "get", "delete"]},
			{apiGroups: [""], resources: ["pods"], verbs: ["list"]},
		]
	}
	RoleBinding: (P.name): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		roleRef: {
			apiGroup: "rbac.authorization.k8s.io"
			kind:     "Role"
			name:     P.name
		}
		subjects: [{kind: "ServiceAccount", name: P.name, namespace: NS}]
	}

	// The pins gate's GitHub token (RenderWorker.promote.github), minted in
	// the management namespace from the App's Secret, and its copy here,
	// through a store that may get that one Secret there and nothing else.
	GithubAccessToken: (G.minted): {
		metadata: {
			namespace: Platform
			labels:    Labels
		}
		spec: {
			appIDRef: {name: G.appSecret, key: "appId"}
			installIDRef: {name: G.appSecret, key: "installationId"}
			auth: privateKey: secretRef: {name: G.appSecret, key: "privateKey"}
			permissions: G.permissions
		}
	}
	ExternalSecret: (G.minted): {
		metadata: {
			namespace: Platform
			labels:    Labels
		}
		spec: {
			refreshInterval: G.refresh
			target: {
				name: G.minted
				// Not Owner: the Secrets Manager's policy lets no identity
				// but the platform's set the owner of a Secret in this
				// namespace, and refuses External Secrets' write with one. A
				// token left behind is of no use after its hour.
				creationPolicy: "Orphan"
			}
			dataFrom: [{
				sourceRef: generatorRef: {
					apiVersion: "generators.external-secrets.io/v1alpha1"
					kind:       "GithubAccessToken"
					name:       G.minted
				}
			}]
		}
	}
	ExternalSecret: (G.secret): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		spec: {
			refreshInterval: G.copyRefresh
			secretStoreRef: {kind: "SecretStore", name: G.store}
			target: {
				name:           G.secret
				creationPolicy: "Owner"
			}
			dataFrom: [{extract: key: G.minted}]
		}
	}
	(#ScopedSecretStore & {
		name:      G.store
		namespace: NS
		source:    Platform
		secrets: [G.minted]
	}).resources

	Deployment: (P.name): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		spec: {
			// One poller, which runs a few steps at a time; the workflow
			// serialises each cluster on its own.
			replicas: 1
			strategy: type: "Recreate"
			selector: matchLabels: app: P.name
			template: {
				metadata: labels: Labels & {app: P.name}
				spec: {
					serviceAccountName: P.name
					// Its token, for the render Jobs, is mounted alone.
					automountServiceAccountToken: true
					enableServiceLinks:           false
					securityContext:              PodSecurity
					affinity: (#Apart & {app: J.name}).out
					containers: [{
						name:  "worker"
						image: R.image
						args: ["worker", "promote"]
						env: [
							{name: "TEMPORAL_ADDRESS", value: TC.address},
							{name: "TEMPORAL_NAMESPACE", value: TC.namespace},
							{name: "TEMPORAL_TOKEN_FILE", value: "\(Mount.temporal)/\(TC.token.key)"},
							{name: "TEMPORAL_CA_FILE", value: "\(Mount.temporal)/\(TC.token.caKey)"},
							{name: "RENDER_WORKER_SOURCE", value: R.source},
							{name: "RENDER_WORKER_CLONE", value: "\(Mount.cache)/distro"},
							{name: "RENDER_WORKER_REGISTRY", value: Mount.registry},
							{name: "RENDER_WORKER_REGISTRIES", value: strings.Join([for T, Q in R.registries {"\(T)=\(Q)"}], ",")},
							{name: "RENDER_WORKER_KEY", value: Mount.key},
							{name: "RENDER_WORKER_JOB_TEMPLATE", value: "\(Mount.job)/job.json"},
							{name: "RENDER_WORKER_GITHUB_TOKEN", value: "\(Mount.github)/\(G.key)"},
							if Sites {{name: "RENDER_WORKER_SITES", value: strings.Join([for T, U in R.renderSites {"\(T)=\(U)"}], ",")}},
							if Sites {{name: "RENDER_WORKER_SITE_CLONES", value: Mount.siteClones}},
							if Sites for E in SiteEnv {E},
							// Go's roots are the system's and every file
							// in roots: the targets' and this cluster's.
							{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(Mount.roots)"},
						]
						resources:       P.resources
						securityContext: ContainerSecurity
						volumeMounts: [
							{name: "temporal", mountPath: Mount.temporal, readOnly: true},
							{name: "roots", mountPath: Mount.roots, readOnly: true},
							{name: "registry", mountPath: Mount.registry, readOnly: true},
							{name: "key", mountPath: Mount.key, readOnly: true},
							{name: "job", mountPath: Mount.job, readOnly: true},
							{name: "github", mountPath: Mount.github, readOnly: true},
							{name: "cache", mountPath: Mount.cache},
							{name: "home", mountPath: Mount.home},
							{name: "tmp", mountPath: "/tmp"},
							if Sites for M in SiteMounts {M},
						]
					}]
					volumes: [
						{name: "temporal", secret: {secretName: TC.token.secret, defaultMode: 0o440}},
						RootsVolume,
						(#RegistryVolume & {robots: P.robots}).out,
						{name: "key", secret: {
							secretName:  P.key
							defaultMode: 0o440
							items: [
								{key: "cosign.key", path: "cosign.key"},
								{key: "cosign.password", path: "cosign.password"},
							]
						}},
						{name: "job", configMap: name: R.job},
						// Optional: with no token the pins gate reads
						// without one, so the worker starts and promotes
						// before the App's Secret is made.
						{name: "github", secret: {
							secretName:  G.secret
							defaultMode: 0o440
							optional:    true
							items: [{key: G.key, path: G.key}]
						}},
						{name: "cache", emptyDir: sizeLimit: "10Gi"},
						{name: "home", emptyDir: sizeLimit: "1Gi"},
						{name: "tmp", emptyDir: sizeLimit: "4Gi"},
						if Sites for V in SiteVolumes {V},
					]
				}
			}
		}
	}
}}).tasks
}}
