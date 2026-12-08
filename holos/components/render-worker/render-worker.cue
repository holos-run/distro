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
}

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

// RenderJob is the template of a render Job. The worker sets its name and
// labels, and its container's args: render --cluster <c> --commit <sha>.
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
				containers: [{
					name:  "render"
					image: R.image
					args: ["render"]
					env: [
						{name: "RENDER_WORKER_SOURCE", value: R.source},
						{name: "RENDER_WORKER_WORKSPACE", value: Mount.work},
						{name: "RENDER_WORKER_REGISTRY", value: Mount.registry},
						{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(Mount.roots)"},
					]
					resources:                J.resources
					securityContext:          ContainerSecurity
					terminationMessagePolicy: "File"
					volumeMounts: [
						{name: "roots", mountPath: Mount.roots, readOnly: true},
						{name: "registry", mountPath: Mount.registry, readOnly: true},
						{name: "work", mountPath: Mount.work},
						{name: "tmp", mountPath: "/tmp"},
					]
				}]
				volumes: [
					RootsVolume,
					(#RegistryVolume & {robots: J.robots}).out,
					{name: "work", emptyDir: sizeLimit: "10Gi"},
					{name: "tmp", emptyDir: sizeLimit: "4Gi"},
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
				for E in also {E},
			]
		}
	}
}

holos: spec: artifacts: [if R.image != _|_ {(#ResourcesArtifact & {resources: {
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
		// ingress gateway, which it dials at temporal-grpc's name, and the
		// Kubernetes API, for the render Jobs.
		"\(P.name)-egress": (#Egress & {
			app:   P.name
			names: R.egress.promote
			also: [
				{
					toEndpoints: [{matchLabels: {
						"k8s:io.kubernetes.pod.namespace":        IngressGateway.namespace
						"gateway.networking.k8s.io/gateway-name": IngressGateway.name
					}}]
					toPorts: [{ports: [{port: "443", protocol: "TCP"}]}]
				},
				{toEntities: ["kube-apiserver"]},
			]
		}).out
		// A render Job's pod: its names alone.
		"\(J.name)-egress": (#Egress & {
			app:   J.name
			names: R.egress.render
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

	// The targets' private roots, beside the cluster's own.
	ConfigMap: (R.roots): {
		metadata: {
			namespace: NS
			labels:    Labels
		}
		data: {for T in R.targets {"\(T).crt": ClusterRoots[T]}}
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
							{name: "RENDER_WORKER_REGISTRIES", value: strings.Join([for T, H in R.registries {"\(T)=\(H)"}], ",")},
							{name: "RENDER_WORKER_KEY", value: Mount.key},
							{name: "RENDER_WORKER_JOB_TEMPLATE", value: "\(Mount.job)/job.json"},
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
							{name: "cache", mountPath: Mount.cache},
							{name: "home", mountPath: Mount.home},
							{name: "tmp", mountPath: "/tmp"},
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
						{name: "cache", emptyDir: sizeLimit: "10Gi"},
						{name: "home", emptyDir: sizeLimit: "1Gi"},
						{name: "tmp", emptyDir: sizeLimit: "4Gi"},
					]
				}
			}
		}
	}
}}).artifact
}]
