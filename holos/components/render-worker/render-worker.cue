package holos

// render-worker is the render worker on the build cluster (RenderWorker,
// components/render-worker.cue): its namespace, its Temporal identity and
// token, the targets' roots, and its two Deployments.
let R = RenderWorker
let NS = R.namespace
let TC = R.temporal

// Labels mark everything here as the worker's.
let Labels = {"app.kubernetes.io/part-of": "render-worker"}

// Mounts are where the worker finds what it is given.
let Mount = {
	temporal: "/etc/render-worker/temporal"
	roots:    "/etc/render-worker/roots"
	registry: "/etc/render-worker/registry"
	key:      "/etc/render-worker/key"
	cache:    "/var/cache/render-worker"
	home:     "/home/worker"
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

	// Nothing reaches the worker's pods; they reach out alone.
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

	for ROLE, W in R.workers {
		ServiceAccount: (W.name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			automountServiceAccountToken: false
		}

		Deployment: (W.name): {
			metadata: {
				namespace: NS
				labels:    Labels
			}
			spec: {
				// One poller per queue, which runs one step at a time;
				// the workflow serialises each cluster on its own.
				replicas: 1
				strategy: type: "Recreate"
				selector: matchLabels: app: W.name
				template: {
					metadata: labels: Labels & {app: W.name}
					spec: {
						serviceAccountName:           W.name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							fsGroup:      65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "worker"
							image: R.image
							args: ["worker", ROLE]
							env: [
								{name: "TEMPORAL_ADDRESS", value: TC.address},
								{name: "TEMPORAL_NAMESPACE", value: TC.namespace},
								{name: "TEMPORAL_TOKEN_FILE", value: "\(Mount.temporal)/\(TC.token.key)"},
								{name: "TEMPORAL_CA_FILE", value: "\(Mount.temporal)/\(TC.token.caKey)"},
								{name: "RENDER_WORKER_SOURCE", value: R.source},
								{name: "RENDER_WORKER_CLONE", value: "\(Mount.cache)/distro"},
								{name: "RENDER_WORKER_REGISTRY", value: Mount.registry},
								if ROLE == "promote" {{name: "RENDER_WORKER_KEY", value: Mount.key}},
								// Go's roots are the system's and every file
								// in roots: the targets' and this cluster's.
								{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(Mount.roots)"},
							]
							resources: W.resources
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "temporal", mountPath: Mount.temporal, readOnly: true},
								{name: "roots", mountPath: Mount.roots, readOnly: true},
								{name: "registry", mountPath: Mount.registry, readOnly: true},
								if ROLE == "promote" {{name: "key", mountPath: Mount.key, readOnly: true}},
								{name: "cache", mountPath: Mount.cache},
								{name: "home", mountPath: Mount.home},
								{name: "tmp", mountPath: "/tmp"},
							]
						}]
						// 0440: root's, with the pod's fsGroup, which the
						// worker runs as, so the worker reads them and
						// nothing else may.
						volumes: [
							{name: "temporal", secret: {secretName: TC.token.secret, defaultMode: 0o440}},
							{name: "roots", projected: sources: [
								{configMap: name: R.roots},
								{configMap: {
									name: PrivateCA.bundle
									items: [{key: PrivateCA.bundleKey, path: "\(Cluster.name).crt"}]
								}},
							]},
							{name: "registry", projected: {
								defaultMode: 0o440
								sources: [for S in W.robots {secret: {
									name: S
									items: [{key: ".dockerconfigjson", path: "\(S)/.dockerconfigjson"}]
								}}]
							}},
							if ROLE == "promote" {{name: "key", secret: {
								secretName:  W.key
								defaultMode: 0o440
								items: [
									{key: "cosign.key", path: "cosign.key"},
									{key: "cosign.password", path: "cosign.password"},
								]
							}}},
							{name: "cache", emptyDir: sizeLimit: "10Gi"},
							{name: "home", emptyDir: sizeLimit: "1Gi"},
							{name: "tmp", emptyDir: sizeLimit: "4Gi"},
						]
					}
				}
			}
		}
	}
}}).artifact}]
