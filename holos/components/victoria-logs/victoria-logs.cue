package holos

// victoria-logs keeps the cluster's logs (Monitoring.logs,
// components/monitoring.cue): VictoriaLogs, one server with one volume.
//
// It answers whoever reaches it with the logs of every project, and has no
// sign-in, so it has no route, and the namespace's NetworkPolicies admit three
// pods: the collector, which writes, the platform's Prometheus, which reads its
// metrics on the same port, and the reader, which asks Kubernetes who may read
// which project's (TelemetryReader). It serves TLS alone, since logs cross the
// network between the nodes.
//
// The fields that the collector writes have a prefix
// (-opentelemetry.consistentPrefix): resource.attribute.holos.project is the
// project of a record, whatever else the record holds.
let L = Monitoring.logs
let Store = L.store
let NS = Store.namespace
let S = Cluster.monitoring.logs
let Data = "/victoria-logs-data"
let TLS = "/etc/victoria-logs/tls"

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.victoriaLogs != _|_ {(#ResourcesTasks & {
	resources: {
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

		ServiceAccount: (Store.name): metadata: namespace: NS

		// It reads the files again when the kubelet updates them.
		Certificate: (Store.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][Store.certificate]
				secretName: Store.secret
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		StatefulSet: (Store.name): {
			metadata: namespace: NS
			spec: {
				replicas:    1
				serviceName: Store.name
				selector: matchLabels: Store.labels
				template: {
					metadata: labels: Store.labels
					spec: {
						serviceAccountName:           Store.name
						automountServiceAccountToken: false
						// It writes what it holds in memory before it stops.
						terminationGracePeriodSeconds: 60
						securityContext: {
							runAsNonRoot:        true
							runAsUser:           65532
							runAsGroup:          65532
							fsGroup:             65532
							fsGroupChangePolicy: "OnRootMismatch"
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							let Pin = Cluster.pins.victoriaLogs
							name:  Store.name
							image: "docker.io/victoriametrics/victoria-logs:v\(Pin.version)@\(Pin.digest)"
							args: [
								"-storageDataPath=\(Data)",
								"-retentionPeriod=\(S.retentionDays)d",
								"-retention.maxDiskUsagePercent=\(Store.maxDiskUsagePercent)",
								"-opentelemetry.consistentPrefix",
								"-httpListenAddr=:\(Store.port)",
								"-tls",
								"-tlsCertFile=\(TLS)/tls.crt",
								"-tlsKeyFile=\(TLS)/tls.key",
								"-tlsMinVersion=TLS13",
								"-http.disableCORS",
								"-loggerFormat=json",
							]
							ports: [{name: "https", containerPort: Store.port}]
							readinessProbe: httpGet: {path: "/health", port: "https", scheme: "HTTPS"}
							resources: {
								requests: {cpu: "50m", memory: S.memory.request}
								limits: memory: S.memory.limit
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "data", mountPath: Data},
								{name: "tls", mountPath: TLS, readOnly: true},
							]
						}]
						volumes: [{name: "tls", secret: {secretName: Store.secret, defaultMode: 0o440}}]
					}
				}
				volumeClaimTemplates: [{
					apiVersion: "v1"
					kind:       "PersistentVolumeClaim"
					metadata: name: "data"
					spec: {
						storageClassName: Storage.defaultClass
						accessModes: ["ReadWriteOnce"]
						resources: requests: storage: S.volumeSize
					}
				}]
			}
		}

		Service: (Store.name): {
			metadata: {
				namespace: NS
				labels:    Store.labels
			}
			spec: {
				selector: Store.labels
				ports: [{name: "https", port: Store.port, targetPort: "https"}]
			}
		}

		NetworkPolicy: "default-deny-ingress": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
			}
		}
		NetworkPolicy: (Store.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: Store.labels
				policyTypes: ["Ingress"]
				ingress: [{
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": L.collector.namespace
						podSelector: matchLabels: L.collector.labels
					}, if Monitoring.enabled {
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}, if TelemetryReader.enabled {
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": TelemetryReader.namespace
						podSelector: matchLabels: TelemetryReader.labels
					}]
					ports: [{protocol: "TCP", port: "https"}]
				}]
			}
		}

		if Monitoring.enabled {
			ServiceMonitor: (Store.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: Store.labels
					endpoints: [{
						port:     "https"
						scheme:   "https"
						interval: "30s"
						tlsConfig: {
							caFile:     Monitoring.caFile
							serverName: Store.host
						}
					}]
				}
			}
			PrometheusRule: (Store.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: Store.name
					rules: [{
						alert: "LogsDropped"
						expr:  "sum by (reason) (increase(vl_rows_dropped_total{namespace=\"\(NS)\"}[15m])) > 0"
						for:   "15m"
						labels: severity: "warning"
						annotations: {
							summary:     "VictoriaLogs refuses log records."
							description: "VictoriaLogs dropped {{ $value | humanize }} records in 15 minutes, for the reason {{ $labels.reason }}."
						}
					}, {
						// It deletes old days to make room, but never the last two.
						alert: "LogsNotKept"
						expr:  "vl_storage_is_read_only{namespace=\"\(NS)\"} > 0"
						for:   "5m"
						labels: severity: "critical"
						annotations: {
							summary:     "The volume of the logs is full."
							description: "VictoriaLogs stores nothing until its volume has room. The logs of the last two days fill it: find the project that writes the most, or make the volume larger."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
