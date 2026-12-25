package holos

// telemetry-reader gives each project of the cluster its own telemetry
// (TelemetryReader, components/telemetry-reader.cue).
//
//   - Its rights: to read the namespaces, whose label says which are projects and
//     whose age when each was claimed; to ask the API server who may read what; to
//     read the one Capability that says which projects have it; to read how the API
//     server proves itself; and to write the one ConfigMap of the keys. It reads no
//     Secret and nothing else of a project.
//   - The namespace is outside the mesh, as those of the stores are. The kube port is
//     open to any source, since the API server calls from a control plane node, which
//     no pod selector matches. The reader answers there only what has the API
//     server's client certificate.
//   - While no replica runs, the group does not answer, and a namespace that is
//     deleted waits. So it runs two, on two nodes where the scheduler can.
let R = TelemetryReader
let NS = R.namespace
let TLS = "/etc/telemetry-reader/tls"
let CA = "/etc/private-ca"
let Issuer = "/etc/telemetry-reader/issuer"
let RBAC = "rbac.authorization.k8s.io"
let Subject = {kind: "ServiceAccount", name: R.name, namespace: NS}

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.telemetryReader != _|_ {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		ServiceAccount: (R.name): metadata: namespace: NS

		// What a project's people read, bound in each project's namespace and
		// nowhere else.
		for _, ROLE in R.roles {
			ClusterRole: (ROLE.name): rules: [{
				apiGroups: [R.group]
				resources: [for S in ROLE.signals {"\(S)/query"}]
				verbs: ["get"]
			}, if len(R.dashboards) > 0 {
				apiGroups: [Perses.group]
				resources: R.dashboards
				verbs: ["get"]
			}]
		}

		ClusterRole: (R.name): rules: [{
			apiGroups: [""]
			resources: ["namespaces"]
			verbs: ["get", "list", "watch"]
		}, {
			apiGroups: ["authorization.k8s.io"]
			resources: ["subjectaccessreviews"]
			verbs: ["create"]
		}, if Perses.enabled {
			apiGroups: ["authentication.k8s.io"]
			resources: ["tokenreviews"]
			verbs: ["create"]
		}]
		ClusterRoleBinding: (R.name): {
			roleRef: {apiGroup: RBAC, kind: "ClusterRole", name: R.name}
			subjects: [Subject]
		}
		Role: {
			"\(R.name)-capability": {
				metadata: namespace: HolosAPI.namespace
				rules: [{
					apiGroups: ["api.holos.run"]
					resources: ["capabilities"]
					resourceNames: [R.capability]
					verbs: ["get"]
				}]
			}
			"\(R.name)-keys": {
				metadata: namespace: R.keys.namespace
				rules: [{
					apiGroups: [""]
					resources: ["configmaps"]
					resourceNames: [R.keys.name]
					verbs: ["get", "patch"]
				}]
			}
		}
		RoleBinding: {
			"\(R.name)-capability": {
				metadata: namespace: HolosAPI.namespace
				roleRef: {apiGroup: RBAC, kind: "Role", name: "\(R.name)-capability"}
				subjects: [Subject]
			}
			"\(R.name)-keys": {
				metadata: namespace: R.keys.namespace
				roleRef: {apiGroup: RBAC, kind: "Role", name: "\(R.name)-keys"}
				subjects: [Subject]
			}
			"\(R.name)-front-proxy": {
				metadata: namespace: "kube-system"
				roleRef: {apiGroup: RBAC, kind: "Role", name: "extension-apiserver-authentication-reader"}
				subjects: [Subject]
			}
		}

		// The reader writes its data, which Argo CD leaves as it is: a field that
		// the render does not have.
		ConfigMap: (R.keys.name): metadata: namespace: R.keys.namespace

		// The pull robot's Secret, which quay's Organization writes here.
		ReferenceGrant: (R.pullSecret): (#RobotGrant & {secret: {namespace: NS, name: R.pullSecret}}).grant

		Certificate: (R.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][R.certificate]
				secretName: "\(R.certificate)-tls"
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		Deployment: (R.name): {
			metadata: {
				namespace: NS
				labels:    R.labels
			}
			spec: {
				replicas: 2
				selector: matchLabels: R.labels
				template: {
					metadata: labels: R.labels
					spec: {
						serviceAccountName: R.name
						imagePullSecrets: [{name: R.pullSecret}]
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							fsGroup:      65532
							seccompProfile: type: "RuntimeDefault"
						}
						topologySpreadConstraints: [{
							maxSkew:           1
							topologyKey:       "kubernetes.io/hostname"
							whenUnsatisfiable: "ScheduleAnyway"
							labelSelector: matchLabels: R.labels
						}]
						containers: [{
							name:  R.name
							image: R.image
							args: [
								"--kube-address=:\(R.ports.kube)",
								"--health-address=:\(R.ports.health)",
								"--metrics-address=:\(R.ports.metrics)",
								"--tls-cert-file=\(TLS)/tls.crt",
								"--tls-key-file=\(TLS)/tls.key",
								"--store-ca-file=\(CA)/\(PrivateCA.bundleKey)",
								for SIGNAL, S in R.stores for X in ["--\(SIGNAL)-url=\(S.url)", "--\(SIGNAL)-kept=\(S.kept)"] {X},
								"--project-queries=\(R.queries)",
								"--capability-namespace=\(HolosAPI.namespace)",
								"--capability=\(R.capability)",
								"--keys-namespace=\(R.keys.namespace)",
								"--keys-configmap=\(R.keys.name)",
								"--keys-kubernetes-file=\(R.keys.files.kubernetes)",
								if Takes.substrate for X in [
									"--keys-actors-file=\(R.keys.files.actors)",
									"--actor-issuer=\(Substrate.issuer)",
									"--actor-ca-file=\(Issuer)/ca.pem",
								] {X},
								if Perses.enabled for X in [
									"--query-address=:\(R.ports.query)",
									"--oidc-issuer=\(Keycloak.issuer)",
									"--oidc-audience=\(Perses.clientId)",
									"--review-address=:\(R.ports.review)",
									"--review-callers=system:serviceaccount:\(Perses.namespace):\(Perses.name)",
									"--review-audience=\(R.review.audience)",
									"--review-programs=\(Perses.operator.user)",
									"--review-programs-audience=\(Perses.operator.audience)",
									"--platform-project=\(Perses.platform)",
									"--platform-metrics-url=http://\(Monitoring.name)-prometheus.\(Monitoring.namespace).svc:9090",
									"--platform-metrics-kept=\(Cluster.monitoring.metrics.retentionDays) days",
								] {X},
							]
							// Under the limit, so that Go gives memory back before the
							// kernel stops it.
							env: [
								{name: "GOMEMLIMIT", value: "400MiB"},
								// For Keycloak, whose certificate the private CA signs, or a
								// public one that the bundle has too.
								if Perses.enabled {name: "SSL_CERT_FILE", value: "\(CA)/\(PrivateCA.bundleKey)"},
							]
							ports: [for N, P in R.ports {name: N, containerPort: P}]
							livenessProbe: httpGet: {path: "/healthz", port: "health"}
							readinessProbe: httpGet: {path: "/readyz", port: "health"}
							resources: {
								requests: {cpu: "50m", memory: "64Mi"}
								limits: memory: "512Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "tls", mountPath: TLS, readOnly: true},
								{name: "private-ca", mountPath: CA, readOnly: true},
								if Takes.substrate {name: "issuer", mountPath: Issuer, readOnly: true},
							]
						}]
						volumes: [{
							name: "tls"
							secret: {secretName: "\(R.certificate)-tls", defaultMode: 0o440}
						}, {
							name: "private-ca"
							configMap: name: PrivateCA.bundle
						}, if Takes.substrate {
							name: "issuer"
							projected: sources: [{clusterTrustBundle: {
								signerName: Substrate.signers.serviceDNS
								labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
								path: "ca.pem"
								// The reader runs without it, and leaves the actors' keys as
								// they are.
								optional: true
							}}]
						}]
					}
				}
			}
		}

		Service: (R.name): {
			metadata: {
				namespace: NS
				labels:    R.labels
			}
			spec: {
				selector: R.labels
				ports: [
					{name: "https", port: 443, targetPort: "kube"},
					{name: "metrics", port: R.ports.metrics, targetPort: "metrics"},
					if Perses.enabled for D in ["query", "review"] {name: D, port: R.ports[D], targetPort: D},
				]
			}
		}
		APIService: "\(R.version).\(R.group)": {
			metadata: annotations: "cert-manager.io/inject-ca-from": "\(NS)/\(R.certificate)"
			spec: {
				group:                R.group
				version:              R.version
				groupPriorityMinimum: 1000
				versionPriority:      15
				service: {
					name:      R.name
					namespace: NS
					port:      443
				}
			}
		}

		NetworkPolicy: "default-deny-ingress": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
			}
		}
		NetworkPolicy: (R.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: R.labels
				policyTypes: ["Ingress"]
				ingress: [{
					ports: [{protocol: "TCP", port: "kube"}]
				}, if Monitoring.enabled {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}]
					ports: [{protocol: "TCP", port: "metrics"}]
				}, if Perses.enabled {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Perses.namespace
						podSelector: matchLabels: Perses.labels
					}]
					ports: [for D in ["query", "review"] {protocol: "TCP", port: D}]
				}]
			}
		}

		if Monitoring.enabled {
			ServiceMonitor: (R.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: R.labels
					endpoints: [{port: "metrics", interval: "30s"}]
				}
			}
		}
	}
}).tasks
}}
