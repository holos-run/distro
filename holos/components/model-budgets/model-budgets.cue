package holos

// model-budgets counts what each project has spent on models today (ModelBudgets,
// components/modelbudgets.cue).
//
//   - It is one pod of three containers: the program that the gateway asks, Envoy's rate
//     limit service, and Valkey, which writes to a volume each second. The last two
//     listen on the pod's loopback, so nothing else can read or change a count.
//   - A second pod would have counts of its own. While this one restarts, model calls go
//     on uncounted.
//   - The mesh admits the model gateway alone to the port of the questions.
//   - capabilities-controller writes the file of the budgets (ModelBudgets.written).
//   - A change of a budget or of a share needs no restart. Envoy's service reads the file
//     again.
let B = ModelBudgets
let NS = B.namespace
let Namespaces = "\(Capabilities.controller.name)-model-shares"
let Controller = {
	kind:      "ServiceAccount"
	name:      Capabilities.controller.name
	namespace: Capabilities.controller.namespace
}
let Restricted = {
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
}

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.modelBudgets != _|_ {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: Istio.ambient & {"pod-security.kubernetes.io/enforce": "restricted"}

		ServiceAccount: (B.name): metadata: namespace: NS

		// The pull robot's Secret, which quay's Organization writes here.
		ReferenceGrant: (B.pullSecret): (#RobotGrant & {secret: {namespace: NS, name: B.pullSecret}}).grant

		// What capabilities-controller needs to write the ConfigMap written, which is not
		// here: the pod waits for it at the first start. The rights are to that one alone,
		// except that RBAC cannot name an object that is not made yet, and to list and
		// watch the namespaces, whose annotations have the shares.
		Role: (B.written.name): {
			metadata: namespace: NS
			rules: [{
				apiGroups: [""]
				resources: ["configmaps"]
				resourceNames: [B.written.name]
				verbs: ["get", "update"]
			}, {
				apiGroups: [""]
				resources: ["configmaps"]
				verbs: ["create"]
			}]
		}
		RoleBinding: (B.written.name): {
			metadata: namespace: NS
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: B.written.name}
			subjects: [Controller]
		}
		ClusterRole: (Namespaces): rules: [{
			apiGroups: [""]
			resources: ["namespaces"]
			verbs: ["get", "list", "watch"]
		}]
		ClusterRoleBinding: (Namespaces): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: Namespaces}
			subjects: [Controller]
		}

		StatefulSet: (B.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			spec: {
				replicas:    1
				serviceName: B.name
				selector: matchLabels: B.labels
				template: {
					metadata: labels: B.labels
					spec: {
						serviceAccountName:           B.name
						automountServiceAccountToken: false
						imagePullSecrets: [{name: B.pullSecret}]
						securityContext: {
							runAsNonRoot:        true
							runAsUser:           65532
							runAsGroup:          65532
							fsGroup:             65532
							fsGroupChangePolicy: "OnRootMismatch"
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "budgets"
							image: B.images.program
							args: [
								"--grpc-address=:\(B.ports.grpc)",
								"--health-address=:\(B.ports.health)",
								"--metrics-address=:\(B.ports.metrics)",
								"--counts-address=127.0.0.1:\(B.ports.counts)",
								"--units-per-dollar=\(B.unitsPerDollar)",
								"--contact=\(B.contact)",
								"--check-timeout=\(B.wait-50)ms",
							]
							env: [{name: "GOMEMLIMIT", value: "50MiB"}]
							ports: [
								{name: "grpc", containerPort: B.ports.grpc},
								{name: "health", containerPort: B.ports.health},
								{name: "metrics", containerPort: B.ports.metrics},
							]
							livenessProbe: httpGet: {path: "/healthz", port: "health"}
							readinessProbe: httpGet: {path: "/healthz", port: "health"}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "64Mi"
							}
							securityContext: Restricted
						}, {
							name:  "counts"
							image: B.images.counts
							command: ["/bin/ratelimit"]
							env: [for N, V in {
								LOG_LEVEL:  "warn"
								LOG_FORMAT: "json"
								// Its own numbers would go to the log, one line for each.
								USE_STATSD:    "false"
								DISABLE_STATS: "true"
								GRPC_HOST:     "127.0.0.1"
								GRPC_PORT:     "\(B.ports.counts)"
								PORT:          "\(B.ports.countsHealth)"
								DEBUG_HOST:    "127.0.0.1"

								// A ConfigMap's files are links to a directory whose name begins
								// with dots. Without the second it reads none, and refuses nothing.
								RUNTIME_ROOT:           "/data"
								RUNTIME_IGNOREDOTFILES: "true"
								RUNTIME_SUBDIRECTORY:   B.domain
								RUNTIME_WATCH_ROOT:     "false"

								REDIS_SOCKET_TYPE: "tcp"
								REDIS_URL:         "127.0.0.1:\(B.ports.store)"
								REDIS_TIMEOUT:     "200ms"

								// It is ready with a budget and with Valkey.
								HEALTHY_WITH_AT_LEAST_ONE_CONFIG_LOADED: "true"
								REDIS_HEALTH_CHECK_PING_INTERVAL:        "5s"
								GOMEMLIMIT:                              "100MiB"
							} {name: N, value: V}]
							ports: [{name: "counts-health", containerPort: B.ports.countsHealth}]
							readinessProbe: httpGet: {path: "/healthcheck", port: "counts-health"}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: Restricted
							// A directory, not a subPath, so that the kubelet changes the file in
							// place.
							volumeMounts: [{name: "budgets", mountPath: "/data/\(B.domain)/config", readOnly: true}]
						}, {
							name:  "store"
							image: B.images.store
							command: ["valkey-server"]
							args: [
								"--bind", "127.0.0.1",
								"--port", "\(B.ports.store)",
								"--dir", "/data",
								"--appendonly", "yes",
								"--appendfsync", "everysec",
								"--save", "",
							]
							readinessProbe: {
								exec: command: ["valkey-cli", "-p", "\(B.ports.store)", "ping"]
								timeoutSeconds: 5
							}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: Restricted
							volumeMounts: [{name: "data", mountPath: "/data"}]
						}]
						volumes: [{name: "budgets", configMap: name: B.written.name}]
					}
				}
				volumeClaimTemplates: [{
					apiVersion: "v1"
					kind:       "PersistentVolumeClaim"
					metadata: name: "data"
					spec: {
						storageClassName: Storage.defaultClass
						accessModes: ["ReadWriteOnce"]
						resources: requests: storage: "1Gi"
					}
				}]
			}
		}

		Service: (B.name): {
			metadata: {
				namespace: NS
				labels:    B.labels
			}
			spec: {
				selector: B.labels
				ports: [
					{name: "grpc", port: B.ports.grpc, targetPort: "grpc", appProtocol: "kubernetes.io/h2c"},
					{name: "metrics", port: B.ports.metrics, targetPort: "metrics"},
				]
			}
		}

		// The metrics count how the questions ended, and name no project. The platform's
		// Prometheus is outside the mesh and has no identity here.
		AuthorizationPolicy: (B.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: B.labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: ["\(Istio.trustDomain)/ns/\(AgentGateway.namespace)/sa/\(AgentGateway.name)"]}]
					to: [{operation: ports: ["\(B.ports.grpc)"]}]
				}, if Monitoring.enabled {
					to: [{operation: ports: ["\(B.ports.metrics)"]}]
				}]
			}
		}

		if Monitoring.enabled {
			ServiceMonitor: (B.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: B.labels
					endpoints: [{port: "metrics", interval: "30s"}]
				}
			}

			// Model calls go on when it fails, so no caller notices.
			PrometheusRule: (B.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: B.name
					rules: [{
						alert: "ModelBudgetsDoNotCount"
						expr:  "sum(rate(model_budget_questions_total{namespace=\"\(NS)\",result=~\"failed|no_budget\"}[10m])) > 0 or absent(up{namespace=\"\(NS)\",service=\"\(B.name)\"} == 1)"
						for:   "10m"
						labels: severity: "warning"
						annotations: {
							summary:     "Model calls go on without being counted against a budget."
							description: "The count of what the projects spend on models has failed for ten minutes. Model calls go on, held by the limits for a minute alone. The logs of the containers budgets and counts have the reason."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
