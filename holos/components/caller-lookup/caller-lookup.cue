package holos

import "strings"

// caller-lookup says which app or agent is behind an actor's token (CallerLookup,
// components/caller-lookup.cue).
//
//   - Its rights: to list the Workloads of the projects, for the names. It reads no
//     Secret and writes nothing.
//   - The mesh admits its callers alone to the port of the questions. kagent is outside
//     the mesh, and admits it by its NetworkPolicy (components/kagent).
//   - It writes nothing to a disk, and no token to its log.
let C = CallerLookup
let NS = C.namespace
let Issuer = "/etc/caller-lookup/issuer"

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.callerLookup != _|_ {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: Istio.ambient & {"pod-security.kubernetes.io/enforce": "restricted"}

		ServiceAccount: (C.name): metadata: namespace: NS

		ClusterRole: (C.name): rules: [{
			apiGroups: [Capabilities.group]
			resources: ["workloads"]
			verbs: ["list"]
		}]
		ClusterRoleBinding: (C.name): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: C.name}
			subjects: [{kind: "ServiceAccount", name: C.name, namespace: NS}]
		}

		// The pull robot's Secret, which quay's Organization writes here.
		ReferenceGrant: (C.pullSecret): (#RobotGrant & {secret: {namespace: NS, name: C.pullSecret}}).grant

		Deployment: (C.name): {
			metadata: {
				namespace: NS
				labels:    C.labels
			}
			spec: {
				replicas: 2
				selector: matchLabels: C.labels
				template: {
					metadata: labels: C.labels
					spec: {
						serviceAccountName: C.name
						imagePullSecrets: [{name: C.pullSecret}]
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
							labelSelector: matchLabels: C.labels
						}]
						containers: [{
							name:  C.name
							image: C.image
							args: [
								"--grpc-address=:\(C.ports.grpc)",
								"--health-address=:\(C.ports.health)",
								"--metrics-address=:\(C.ports.metrics)",
								"--token-headers=\(strings.Join(C.headers, ","))",
								"--actor-issuer=\(Substrate.issuer)",
								"--actor-ca-file=\(Issuer)/ca.pem",
								if Takes.kagent {"--kagent-address=\(Kagent.release)-controller.\(Kagent.namespace).svc.\(Cluster.network.dnsDomain):\(Kagent.controller.port)"},
								"--wait=\(C.wait)ms",
							]
							env: [{name: "GOMEMLIMIT", value: "100MiB"}]
							ports: [for N, P in C.ports {name: N, containerPort: P}]
							livenessProbe: httpGet: {path: "/healthz", port: "health"}
							readinessProbe: httpGet: {path: "/readyz", port: "health"}
							// The Service stops sending to it before it stops answering.
							lifecycle: preStop: sleep: seconds: 5
							resources: {
								requests: {cpu: "20m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [{name: "issuer", mountPath: Issuer, readOnly: true}]
						}]
						volumes: [{
							name: "issuer"
							projected: sources: [{clusterTrustBundle: {
								signerName: Substrate.signers.serviceDNS
								labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
								path: "ca.pem"
							}}]
						}]
					}
				}
			}
		}

		Service: (C.name): {
			metadata: {
				namespace: NS
				labels:    C.labels
			}
			spec: {
				selector: C.labels
				ports: [
					{name: "grpc", port: C.ports.grpc, targetPort: "grpc", appProtocol: "kubernetes.io/h2c"},
					{name: "metrics", port: C.ports.metrics, targetPort: "metrics"},
				]
			}
		}

		// The metrics count how the lookups ended, and name no project. The platform's
		// Prometheus is outside the mesh and has no identity here.
		AuthorizationPolicy: (C.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: C.labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: [for _, A in C.callers {"\(Istio.trustDomain)/ns/\(A.namespace)/sa/\(A.serviceAccount)"}]}]
					to: [{operation: ports: ["\(C.ports.grpc)"]}]
				}, if Monitoring.enabled {
					to: [{operation: ports: ["\(C.ports.metrics)"]}]
				}]
			}
		}

		if Monitoring.enabled {
			ServiceMonitor: (C.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: C.labels
					endpoints: [{port: "metrics", interval: "30s"}]
				}
			}

			// Its calls go on when it fails, so no caller notices. It cannot count the
			// calls that never reach it, which the gateway's own log has alone.
			PrometheusRule: (C.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: C.name
					rules: [{
						alert: "CallersHaveNoName"
						expr:  "sum(rate(caller_lookup_seconds_count{namespace=\"\(NS)\",result=~\"failed|refused\"}[30m])) > 0.1 * sum(rate(caller_lookup_seconds_count{namespace=\"\(NS)\"}[30m]))"
						for:   "30m"
						labels: severity: "warning"
						annotations: {
							summary:     "The model gateway's records do not say which agent called."
							description: "More than a tenth of the lookups of a caller's name fail. Model calls go on. The log of caller-lookup has the reason."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
