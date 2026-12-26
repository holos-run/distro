package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// The Alertmanager of the projects (Monitoring.projects.alerts), which the
// Prometheus of the projects sends its alerts to (the See_What_Runs planning
// project, alerts-reach-a-projects-people). docs/project-alerts.md is for a
// project's people and for the platform team.
//
// Three things keep the projects apart in it:
//
//   - An alert is sorted by its label namespace, which the operator puts in the route
//     of each AlertmanagerConfig. The Prometheus writes the alert's project over that
//     label, so an alert reaches the receivers of its own project alone.
//   - All projects share one configuration, and Alertmanager refuses all of it for one
//     value that it cannot read. The rules below refuse each such value, and
//     TestProjectAlerts (holos/rendertest) holds them to it.
//   - All projects share its memory and its few workers. So a project writes no
//     template, which can make a text of any size, no regular expression but a list
//     of texts, and nothing that puts one alert in many groups.
//   - The operator reads one Secret in a project, by its name (receiverSecret), and
//     the rules let a receiver name no other. So nobody reads another Secret of the
//     project through a receiver.
//
// The rules also hold the hosts to the platform team's list, and say so in clear
// words. They cannot see a URL that is in the Secret. What holds is the network:
// Alertmanager can connect to the hosts of the list and to nothing else.
_Alerts: {
	let M = Monitoring
	let P = M.projects
	let A = P.alerts
	let NS = P.namespace
	let S = Cluster.monitoring.projects.alerts

	// defaults is the name of the rules that every project has.
	defaults: "every-project"

	let Restricted = {
		allowPrivilegeEscalation: false
		readOnlyRootFilesystem:   true
		capabilities: drop: ["ALL"]
	}

	// Page is where a message leads: the project's dashboard, which shows its alerts.
	// Alertmanager's own page has every project's, and no route.
	let Page = [if Perses.enabled {"\(Perses.url)/projects/{{ .CommonLabels.\(P.label) }}/dashboards/project"}, "{{ .ExternalURL }}"][0]

	// Templates take the place of the texts that Alertmanager ships. Those link to its
	// own page and to Prometheus's, which no project can open. A project's receiver
	// has no template of its own.
	let Line = "{{ .Labels.alertname }}: {{ or .Annotations.description .Annotations.summary }}"
	let Templates = """
		{{ define "__alertmanager" }}\(Brand.name) alerts{{ end }}
		{{ define "__alertmanagerURL" }}\(Page){{ end }}
		{{ define "__subject" }}[{{ .Status | toUpper }}] {{ .CommonLabels.alertname }} in {{ .CommonLabels.\(P.label) }} on \(Cluster.name){{ end }}
		{{ define "__text_alert_list" }}{{ range . }}\(Line)
		{{ range .Labels.SortedPairs }} - {{ .Name }} = {{ .Value }}
		{{ end }}{{ end }}{{ end }}
		{{ define "slack.default.text" }}{{ range .Alerts }}{{ .Status | toUpper }} \(Line)
		{{ end }}{{ end }}
		{{ define "email.default.html" }}<!DOCTYPE html>
		<html><body>
		{{ range .Alerts }}<p><strong>{{ .Status | toUpper }} {{ .Labels.alertname }}</strong><br>{{ or .Annotations.description .Annotations.summary }}</p>
		<ul>{{ range .Labels.SortedPairs }}<li>{{ .Name }} = {{ .Value }}</li>{{ end }}</ul>
		{{ end }}<p><a href="{{ template "__alertmanagerURL" . }}">The dashboard of the project</a></p>
		</body></html>{{ end }}

		"""

	// DNS lets a pod ask for names alone, and nothing else of the DNS.
	let DNS = {
		names: [...string]
		out: {
			toEndpoints: [{matchLabels: {
				"k8s:io.kubernetes.pod.namespace": "kube-system"
				"k8s-app":                         "kube-dns"
			}}]
			toPorts: [{
				ports: [{port: "53", protocol: "ANY"}]
				rules: dns: [for N in names {matchName: N}]
			}]
		}
	}

	// ByPlatform is what lets the platform's own Prometheus in at a port.
	let ByPlatform = {
		from: [{
			namespaceSelector: matchLabels: "kubernetes.io/metadata.name": M.namespace
			podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
		}]
	}

	resources: {
		ServiceAccount: (A.object): {
			metadata: namespace: NS
			automountServiceAccountToken: false
		}
		ServiceAccount: (A.operator.name): metadata: namespace: NS

		// What the operator may do. In a project it reads the AlertmanagerConfigs and
		// one Secret, by its name, and says in the status and in an Event what is
		// wrong with one. It has no right to Prometheus's kinds, so it runs none.
		ClusterRole: (A.operator.name): rules: [{
			apiGroups: [P.group]
			resources: [P.kinds.AlertmanagerConfig]
			verbs: ["get", "list", "watch"]
		}, {
			apiGroups: [P.group]
			resources: ["\(P.kinds.AlertmanagerConfig)/status"]
			verbs: ["update", "patch"]
		}, {
			apiGroups: [""]
			resources: ["secrets", "configmaps"]
			resourceNames: [A.receiverSecret]
			verbs: ["get", "list", "watch"]
		}, {
			apiGroups: [""]
			resources: ["namespaces"]
			verbs: ["get", "list", "watch"]
		}, {
			apiGroups: ["events.k8s.io"]
			resources: ["events"]
			verbs: ["create", "patch"]
		}, {
			apiGroups: ["storage.k8s.io"]
			resources: ["storageclasses"]
			verbs: ["get"]
		}]
		ClusterRoleBinding: (A.operator.name): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: A.operator.name}
			subjects: [{kind: "ServiceAccount", name: A.operator.name, namespace: NS}]
		}
		// Where it runs the Alertmanager.
		Role: (A.operator.name): {
			metadata: namespace: NS
			rules: [{
				apiGroups: [P.group]
				resources: ["alertmanagers", "alertmanagers/finalizers", "alertmanagers/status"]
				verbs: ["get", "list", "watch", "update", "patch"]
			}, {
				apiGroups: ["apps"]
				resources: ["statefulsets"]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}, {
				apiGroups: [""]
				resources: ["secrets", "configmaps"]
				verbs: ["get", "list", "watch", "create", "update", "delete"]
			}, {
				apiGroups: [""]
				resources: ["services", "services/finalizers"]
				verbs: ["get", "create", "update", "delete"]
			}, {
				apiGroups: [""]
				resources: ["pods"]
				verbs: ["list"]
			}]
		}
		RoleBinding: (A.operator.name): {
			metadata: namespace: NS
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: A.operator.name}
			subjects: [{kind: "ServiceAccount", name: A.operator.name, namespace: NS}]
		}
		Deployment: (A.operator.name): {
			metadata: {
				namespace: NS
				labels:    A.operator.labels
			}
			spec: {
				replicas: 1
				selector: matchLabels: A.operator.labels
				template: {
					metadata: labels: A.operator.labels
					spec: {
						serviceAccountName: A.operator.name
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65534
							runAsGroup:   65534
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name: "operator"
							let O = M.images.operator
							let R = M.images.configReloader
							image: "quay.io/prometheus-operator/prometheus-operator:\(O.tag)@sha256:\(O.sha)"
							args: [
								"--alertmanager-instance-namespaces=\(NS)",
								"--prometheus-instance-namespaces=\(NS)",
								"--thanos-ruler-instance-namespaces=\(NS)",
								"--secret-field-selector=metadata.name=\(A.receiverSecret)",
								"--configmap-field-selector=metadata.name=\(A.receiverSecret)",
								"--prometheus-config-reloader=quay.io/prometheus-operator/prometheus-config-reloader:\(R.tag)@sha256:\(R.sha)",
								"--config-reloader-cpu-request=10m",
								"--config-reloader-cpu-limit=0",
								"--config-reloader-memory-request=32Mi",
								"--config-reloader-memory-limit=64Mi",
								"--kubelet-endpoints=false",
								"--localhost=127.0.0.1",
								"--web.listen-address=:\(A.operator.port)",
								"--disable-pprof",
							]
							ports: [{name: "http", containerPort: A.operator.port}]
							for PROBE in ["livenessProbe", "readinessProbe"] {
								(PROBE): httpGet: {path: "/healthz", port: "http"}
							}
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "256Mi"
							}
							securityContext: Restricted
						}]
					}
				}
			}
		}

		Certificate: (A.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][A.certificate]
				secretName: A.secret
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		ConfigMap: "\(A.object)-templates": {
			metadata: namespace:   NS
			data: "projects.tmpl": Templates
		}

		// The start of the configuration. An alert that no project's route takes is
		// kept, and nobody is told.
		AlertmanagerConfig: platform: {
			metadata: namespace: NS
			spec: {
				route: {
					receiver: "nobody"
					groupBy: ["alertname", "namespace"]
					groupWait:      "30s"
					groupInterval:  "5m"
					repeatInterval: "12h"
				}
				receivers: [{name: "nobody"}]
			}
		}

		Alertmanager: (P.name): {
			metadata: namespace: NS
			spec: {
				let I = M.images.alertmanager
				image:    "quay.io/prometheus/alertmanager:\(I.tag)@sha256:\(I.sha)"
				version:  strings.TrimSuffix(I.tag, "-distroless")
				replicas: 1
				externalUrl: [if Perses.enabled {Perses.url}, "https://\(A.host):\(A.port)"][0]
				routePrefix: "/"
				retention:   "120h"

				serviceAccountName:           A.object
				automountServiceAccountToken: false
				// In the mesh, its pod alone, so that a project can let it in by name.
				podMetadata: labels: Istio.ambient
				securityContext: {
					runAsNonRoot: true
					runAsUser:    1000
					runAsGroup:   2000
					fsGroup:      2000
					seccompProfile: type: "RuntimeDefault"
				}
				resources: {
					requests: {cpu: "10m", memory: S.memory.request}
					limits: memory: S.memory.limit
				}
				storage: volumeClaimTemplate: spec: {
					storageClassName: Storage.defaultClass
					accessModes: ["ReadWriteOnce"]
					resources: requests: storage: S.volumeSize
				}
				web: tlsConfig: {
					cert: secret: {name: A.secret, key: "tls.crt"}
					keySecret: {name: A.secret, key: "tls.key"}
					minVersion: "TLS13"
				}
				// The name of a host is asked for as it is, and not first with each
				// of the cluster's domains behind it, which the network refuses.
				dnsConfig: options: [{name: "ndots", value: "1"}]

				// The metrics of the messages name the receiver, and with it the
				// project (the ScrapeConfig alerts).
				enableFeatures: ["receiver-name-in-metrics"]

				alertmanagerConfiguration: {
					name: "platform"
					global: resolveTimeout: "5m"
					templates: [{configMap: {name: "\(A.object)-templates", key: "projects.tmpl"}}]
				}
				alertmanagerConfigSelector: {}
				alertmanagerConfigNamespaceSelector: _Projects
				alertmanagerConfigMatcherStrategy: type: "OnNamespace"
			}
		}

		Service: (A.object): {
			metadata: {
				namespace: NS
				labels: "app.kubernetes.io/name": A.object
			}
			spec: {
				selector: A.labels
				ports: [{name: "web", port: A.port, targetPort: "web"}]
			}
		}
		Service: (A.operator.name): {
			metadata: {
				namespace: NS
				labels:    A.operator.labels
			}
			spec: {
				selector: A.operator.labels
				ports: [{name: "http", port: A.operator.port, targetPort: "http"}]
			}
		}

		// It has no sign-in and holds every project's alerts, so two programs may reach
		// it: the Prometheus of the projects, by its name in the mesh, and the
		// platform's Prometheus, which is outside the mesh and which the NetworkPolicy
		// names.
		AuthorizationPolicy: (A.object): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: A.labels
				action: "ALLOW"
				rules: [
					for FROM in [{principals: [P.principal]}, {notPrincipals: ["*"]}] {
						from: [{source: FROM}]
						to: [{operation: ports: ["\(A.port)"]}]
					},
				]
			}
		}
		// Out, it reaches nothing but what the CiliumNetworkPolicy opens.
		NetworkPolicy: (A.object): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: A.labels
				policyTypes: ["Ingress", "Egress"]
				ingress: [
					{ports: [{protocol: "TCP", port: 15008}]},
					ByPlatform & {ports: [{protocol: "TCP", port: "web"}]},
				]
				egress: []
			}
		}
		NetworkPolicy: (A.operator.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: A.operator.labels
				policyTypes: ["Ingress"]
				ingress: [ByPlatform & {ports: [{protocol: "TCP", port: "http"}]}]
			}
		}
		if len(A.outside)+len(A.inside) > 0 {
			CiliumNetworkPolicy: "\(A.object)-receivers": {
				apiVersion: "cilium.io/v2"
				metadata: namespace: NS
				spec: {
					endpointSelector: matchLabels: A.labels
					egress: [
						(DNS & {names: list.Concat([
							[for H in A.outside {H.host}],
							[for H in A.inside for N in [H.host, "\(H.host).\(Cluster.network.dnsDomain)"] {N}],
						])
						}).out,
						// Each by its name, and over TLS by the name that TLS asks for too,
						// since many names can share an address.
						for H in A.outside {
							toFQDNs: [{matchName: H.host}]
							toPorts: [{
								ports: [{port: "\(H.port)", protocol: "TCP"}]
								if H.tls {serverNames: [H.host]}
							}]
						},
						// The pods of a project's Service, through the mesh.
						for H in A.inside {
							toEndpoints: [{matchLabels: {
								"k8s:io.kubernetes.pod.namespace": H.project
								H.pods
							}}]
							toPorts: [{ports: [{port: "15008", protocol: "TCP"}]}]
						},
					]
				}
			}
		}

		// What a project may read of its messages: how many went out and how many
		// failed, for each receiver. The receiver's name in Alertmanager is
		// <project>/<AlertmanagerConfig>/<receiver>.
		ScrapeConfig: alerts: {
			metadata: {
				namespace: NS
				labels: prometheus: P.name
			}
			spec: {
				staticConfigs: [{targets: ["\(A.host):\(A.port)"]}]
				scheme:         "HTTPS"
				jobName:        A.object
				scrapeInterval: "60s"
				// Each receiver has 14 series for a kind: one, and one for each reason
				// to fail. The limit of a project's target would lose them all.
				sampleLimit: 100000
				tlsConfig: {
					ca: configMap: {name: PrivateCA.bundle, key: PrivateCA.bundleKey}
					serverName: A.host
				}
				metricRelabelings: [
					{sourceLabels: ["__name__", "receiver_name"], regex: "alertmanager_notifications(_failed)?_total;[^/]+/.+", action: "keep"},
					{sourceLabels: ["receiver_name"], regex: "([^/]+)/.+", targetLabel: P.label},
					{regex: "instance", action: "labeldrop"},
				]
			}
		}

		// How the two do, for the platform's Prometheus.
		ServiceMonitor: (A.object): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: "app.kubernetes.io/name": A.object
				endpoints: [{
					port:     "web"
					scheme:   "https"
					interval: "30s"
					tlsConfig: {
						caFile:     M.caFile
						serverName: A.host
					}
				}]
			}
		}
		ServiceMonitor: (A.operator.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: A.operator.labels
				endpoints: [{port: "http", interval: "30s"}]
			}
		}
		PrometheusRule: (A.object): {
			metadata: {
				namespace: NS
				labels: prometheus: M.name
			}
			spec: groups: [{
				name: A.object
				let Job = "job=\"\(A.object)\""
				let Operator = "job=\"\(A.operator.name)\""
				rules: [{
					alert: "ProjectAlertsDown"
					expr:  "absent(up{\(Job)} == 1)"
					for:   "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "No project is told of its alerts."
						description: "The Alertmanager of the projects has not answered for 10 minutes. The alerts still show on the dashboards of the projects."
					}
				}, {
					alert: "ProjectAlertsConfigRefused"
					expr:  "alertmanager_config_last_reload_successful{\(Job)} == 0 or max_over_time(prometheus_operator_syncs{\(Operator),status=\"failed\"}[5m]) > 0 or absent(up{\(Operator)} == 1)"
					for:   "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "The Alertmanager of the projects does not get its configuration."
						description: "It runs with the last one that worked, so no new AlertmanagerConfig of any project has an effect. The logs of \(A.operator.name) and of \(A.object)-0 name the fault. If one project's object is the cause, add the project to monitoring.projects.stopped (clusters.cue), and tell its owners."
					}
				}, {
					alert: "ProjectAlertsNotSent"
					expr:  "sum by (receiver_name) (increase(alertmanager_notifications_failed_total{\(Job)}[1h])) > 0 and sum by (receiver_name) (increase(alertmanager_notifications_total{\(Job)}[1h])) - sum by (receiver_name) (increase(alertmanager_notifications_failed_total{\(Job)}[1h])) <= 0"
					for:   "1h"
					labels: severity: "info"
					annotations: {
						summary:     "The alerts of a project do not reach a receiver."
						description: "No message to the receiver {{ $labels.receiver_name }}, whose name starts with the project's, went out for an hour. Its host may not be on the list (monitoring.projects.alerts.receivers, clusters.cue)."
					}
				}, {
					alert: "ProjectAlertsTooMany"
					expr:  "alertmanager_alerts{\(Job),state=\"active\"} > 10000 or alertmanager_dispatcher_aggregation_groups{\(Job)} > 20000"
					for:   "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "The projects have very many alerts."
						description: "The Alertmanager of the projects holds {{ $value }} alerts or groups of them, and can run out of memory. Find the project that has the most with count by (\(P.label)) (ALERTS) in the Prometheus of the projects, and ask its owners, or stop it (monitoring.projects.stopped, clusters.cue)."
					}
				}]
			}]
		}

		// The alerts that every project has. They read what the platform measures, so a
		// project does nothing for them. One comes within ten minutes: a metric is up to
		// two minutes old here, a rule waits at most five more, and a message goes out 30
		// seconds after that.
		//
		// An app on Substrate that ends by itself is no crash there: the next request
		// finds nothing that answers. No metric says so, and none says that an app could
		// not start for the first time. The status of its Workload does.
		PrometheusRule: (defaults): {
			metadata: {
				namespace: NS
				labels: prometheus: P.name
			}
			let Pod = "\(P.label), pod"
			let Container = "\(Pod), container"
			let Wrong = Capabilities.backups.wrong & {by: P.label}

			// Few is at most 20 alerts of a rule for each project. A project can
			// send series of these names too, as many as it likes, and a limit
			// of the group would let one project stop the rule for all.
			let Few = {
				in:  string
				out: "topk by (\(P.label)) (20, \(in))"
			}
			spec: groups: [{
				name: defaults
				rules: [{
					alert: "ContainerCrashes"
					// Kubernetes waits before a start when the last ones were soon after one
					// another. A container that runs for a while each time never waits.
					// The last part ends the alert when the pod is gone, not an hour later.
					expr: (Few & {in: "max by (\(Container)) (kube_pod_container_status_restarts_total) >= 3 and max by (\(Container)) (max_over_time(kube_pod_container_status_waiting_reason{reason=\"CrashLoopBackOff\"}[10m])) > 0 or max by (\(Container)) (increase(kube_pod_container_status_restarts_total[1h])) >= 3 and max by (\(Container)) (kube_pod_container_status_restarts_total)"}).out
					for: "1m"
					labels: severity: "warning"
					annotations: {
						summary:     "A container crashes again and again."
						description: "The container {{ $labels.container }} of the pod {{ $labels.pod }} ends and starts again, three times or more. Its log says why: kubectl logs {{ $labels.pod }} -c {{ $labels.container }} --previous"
					}
				}, {
					alert: "PodCannotStart"
					expr: (Few & {in: "max by (\(Pod)) (kube_pod_container_status_waiting_reason{reason=~\"ErrImagePull|ImagePullBackOff|InvalidImageName|CreateContainerConfigError|CreateContainerError|RunContainerError\"}) > 0 or max by (\(Pod)) (kube_pod_status_phase{phase=\"Pending\"}) > 0"}).out
					for: "5m"
					labels: severity: "warning"
					annotations: {
						summary:     "A pod cannot start."
						description: "The pod {{ $labels.pod }} has waited for 5 minutes, for its image, its configuration, a volume or room on a node. This says for which: kubectl describe pod {{ $labels.pod }}"
					}
				}, for KIND, W in {
					Deployment: {metrics: "kube_deployment_spec_replicas", has: "kube_deployment_status_replicas", why: "The cluster refuses to make them, such as for a limit of the project."}
					StatefulSet: {metrics: "kube_statefulset_replicas", has: "kube_statefulset_status_replicas", why: "The cluster refuses to make them, such as for a limit of the project, or waits for one that is not ready."}
				} {
					let L = strings.ToLower(KIND)
					alert: "\(KIND)HasTooFewPods"
					expr: (Few & {in: "max by (\(P.label), \(L)) (\(W.metrics)) - max by (\(P.label), \(L)) (\(W.has)) > 0"}).out
					for: "5m"
					labels: severity: "warning"
					annotations: {
						summary:     "A \(KIND) has too few pods."
						description: "The \(KIND) {{ $labels.\(L) }} has {{ $value }} pods fewer than it asks for. \(W.why) This says why: kubectl describe \([if KIND == "Deployment" {"replicaset"}, "statefulset {{ $labels.statefulset }}"][0])"
					}
				}, if Capabilities.backups.enabled for R in [{
					alert: "PostgresHasNoNewBackup"
					expr: (Few & {in: Wrong.noCopy}).out
					for: "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "A database has no new backup."
						description: "The PostgreSQL server {{ $labels.server }} has no full copy of the last \(Capabilities.backups.copyHours) hours, or never had one. These say why, such as a quota with no room: kubectl get events --field-selector reason=NotBackedUp, and kubectl describe cluster.postgresql.cnpg.io {{ $labels.server }}. The platform team is told too."
					}
				}, {
					alert: "PostgresLogNotSaved"
					expr: (Few & {in: Wrong.noLog}).out
					for: "15m"
					labels: severity: "critical"
					annotations: {
						summary:     "What a database writes now is not backed up."
						description: "The log of the PostgreSQL server {{ $labels.server }} does not reach its backup. What changes now cannot be restored, and the server stops when its volume is full. The condition ContinuousArchiving says why: kubectl describe cluster.postgresql.cnpg.io {{ $labels.server }}. The platform team is told too."
					}
				}] {R}, if Takes.substrate {
					// A crash is counted in a series of its own that starts at 1, which is no
					// increase. So a series that was not there ten minutes ago counts too,
					// where the platform's metrics were.
					alert: "AppCrashed"
					let Crashes = "ate_actor_crashes_total"
					expr: (Few & {in: "sum by (\(P.label), service_name) (increase(\(Crashes)[10m]) > 0 or (\(Crashes) unless \(Crashes) offset 10m) and on () (up{job=\"scrapeConfig/\(NS)/platform\",\(P.label)=\"\"} offset 10m == 1)) > 0"}).out
					labels: severity: "warning"
					annotations: {
						summary:     "An app crashed."
						description: "The app {{ $labels.service_name }} crashed in the last 10 minutes, most often since it needed more memory than it may have. What it kept in memory since it last slept is lost. The dashboard app shows its memory and its log."
					}
				}]
			}]
		}

		// The operator puts what is in the Secret into the one configuration, which has
		// to fit into a Secret itself. So a project's has a limit to its size.
		// Alertmanager also runs the address of a webhook and the key of PagerDuty as a
		// template, for each message, so a value has no "{{". The values are in base64
		// here, where "{{" has one of three forms, by where it starts. A refusal names
		// no value.
		let SECRET = "\(TelemetryReader.capability)-\(A.receiverSecret)"
		ValidatingAdmissionPolicy: (SECRET): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				failurePolicy: "Fail"
				matchConstraints: {
					namespaceSelector: matchExpressions: [{key: "holos.run/project", operator: "Exists"}]
					resourceRules: [{
						apiGroups: [""]
						apiVersions: ["v1"]
						operations: ["CREATE", "UPDATE"]
						resources: ["secrets"]
						scope: "Namespaced"
					}]
				}
				matchConditions: [{
					name:       "of-the-receivers"
					expression: "object.metadata.name == '\(A.receiverSecret)'"
				}]
				validations: [{
					// The value is in base64, four characters for three.
					expression: "size(object.?data.orValue({})) <= 10 && object.?data.orValue({}).all(k, size(object.data[k]) <= 1336)"
					message:    "The Secret \(A.receiverSecret) holds the keys of the project's alert receivers. It may have at most 10 keys with 1000 characters in each."
					reason:     "Forbidden"
				}, {
					expression: "object.?data.orValue({}).all(k, !object.data[k].matches('^([A-Za-z0-9+/]{4})*(e3[s-v]|.[HXn3]t7|..[BFJNRVZdhlptx159]7e[w-z0-9+/])'))"
					message:    "The Secret \(A.receiverSecret) may not have {{ in a value: a receiver takes no template."
					reason:     "Forbidden"
				}]
			}
		}
		ValidatingAdmissionPolicyBinding: (SECRET): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: SECRET
				validationActions: ["Deny"]
			}
		}
	}

	// rules are what a project may write in an AlertmanagerConfig. A receiver takes no
	// template, no header and no proxy, and its messages have the platform's text.
	rules: {
		version: "v1alpha1"
		let Receivers = "dyn(object).spec.?receivers.orValue([])"
		let Route = "dyn(object).spec.?route.orValue({})"

		// Routes are the route and those in it, which are free of a schema.
		let Routes = "([\(Route)] + \(Route).?routes.orValue([]))"
		let Label = "[A-Za-z_][A-Za-z0-9_]{0,99}"
		let Duration = "^([1-9][0-9]?[smh]|[1-7]d)$"
		let Address = "[A-Za-z0-9._%+=-]{1,64}@[A-Za-z0-9.-]{1,190}"
		let Fields = ["receiver", "groupBy", "groupWait", "groupInterval", "repeatInterval", "matchers[].name", "matchers[].value", "matchers[].matchType"]

		// Kinds are the kinds of receivers, each by its field and by its name in the
		// platform team's list. Another kind of the operator's is not here: a wrong
		// value in the Secret of a Teams receiver stops the configuration of all.
		let Kinds = {webhook: "webhookConfigs", slack: "slackConfigs", pagerduty: "pagerdutyConfigs", email: "emailConfigs"}
		let Listed = {for KIND, _ in Kinds {(KIND): [for HOST, H in *A.receivers[KIND] | {} {host: HOST, port: H.port}]}}

		// Each is a list of what F says of each configuration of a kind.
		let Each = {
			kind: string
			F:    string
			out:  "\(Receivers).map(r, r.?\(Kinds[kind]).orValue([]).filter(c, \(F))).filter(l, size(l) > 0)"
		}

		// All is whether F holds for each.
		let All = {
			kind: string
			F:    string
			out:  "\(Receivers).all(r, r.?\(Kinds[kind]).orValue([]).all(c, \(F)))"
		}

		allowed: list.Concat([
			["spec.receivers[].name"],
			[for F in Fields for AT in ["spec.route", "spec.route.routes[]"] {"\(AT).\(F)"}],
			[for F in ["url", "urlSecret.key", "sendResolved", "httpConfig.authorization.credentials.key"] {"spec.receivers[].webhookConfigs[].\(F)"}],
			[for F in ["sendResolved", "channel"] {"spec.receivers[].slackConfigs[].\(F)"}],
			[for F in ["sendResolved"] {"spec.receivers[].pagerdutyConfigs[].\(F)"}],
			[for F in ["sendResolved", "authUsername", "authPassword.key"] {"spec.receivers[].emailConfigs[].\(F)"}],
		])
		required: list.Concat([
			["spec.route.receiver", "spec.receivers[].name"],
			[for F in ["apiURL.name", "apiURL.key"] {"spec.receivers[].slackConfigs[].\(F)"}],
			[for F in ["routingKey.name", "routingKey.key"] {"spec.receivers[].pagerdutyConfigs[].\(F)"}],
			[for F in ["to", "from", "smarthost"] {"spec.receivers[].emailConfigs[].\(F)"}],
		])
		values: {
			for F in ["webhookConfigs[].urlSecret", "webhookConfigs[].httpConfig.authorization.credentials", "slackConfigs[].apiURL", "pagerdutyConfigs[].routingKey", "emailConfigs[].authPassword"] {
				"spec.receivers[].\(F).name": [A.receiverSecret]
			}
			"spec.receivers[].webhookConfigs[].httpConfig.authorization.type": ["Bearer"]
			"spec.receivers[].pagerdutyConfigs[].severity": ["critical", "error", "warning", "info"]
			"spec.receivers[].emailConfigs[].requireTLS": [true]
		}
		most: "spec.receivers[].webhookConfigs[].maxAlerts": 100

		checks: list.Concat([[
			// The hosts first, since these are what a person has to ask for.
			{
				let Starts = [for H in Listed.webhook {
					let Inside = strings.HasSuffix(H.host, ".svc")
					let Usual = [if Inside {80}, 443][0]
					scheme: [if Inside {"http"}, "https"][0]
					port: [if H.port == Usual {""}, ":\(H.port)"][0]
					host: H.host
				}]
				let Pattern = "^(" + strings.Join([for T in Starts {"\(T.scheme)://\(strings.Replace(T.host, ".", "[.]", -1))\(T.port)"}], "|") + ")([/?]([-A-Za-z0-9._~/?=&+:@,;!$*]|%[0-9A-Fa-f]{2})*)?$"
				let Wrong = (Each & {
					kind: "webhook"
					F: [
						if len(Starts) == 0 {"has(c.url)"},
						"has(c.url) && !(size(c.url) <= 500 && c.url.matches(\(json.Marshal(Pattern))))",
					][0]
				}).out
				let URL = "\(Wrong)[0][0].url"
				let May = [
					if len(Starts) == 0 {"no host is open for alerts on this cluster yet"},
					"spec.receivers[].webhookConfigs[].url may be \(strings.Join([for T in Starts {"\(T.scheme)://\(T.host)\(T.port)"}], " or ")), with a path of letters, digits and signs after it, and at most 500 characters in all",
				][0]
				expression: "size(\(Wrong)) == 0"
				message:    May
				says:       "'the alerts may not go to the host ' + (isURL(\(URL)) ? url(\(URL)).getHostname() : \(URL)) + ': ' + \(json.Marshal(May))"
			},
			{
				let Hosts = [for H in Listed.email {"\(H.host):\(H.port)"}]
				let Wrong = (Each & {kind: "email", F: "!(c.?smarthost.orValue('') in \(json.Marshal(Hosts)))"}).out
				let May = [
					if len(Hosts) == 0 {"no mail server is open for alerts on this cluster yet"},
					"spec.receivers[].emailConfigs[].smarthost may be \(strings.Join(Hosts, " or "))",
				][0]
				expression: "size(\(Wrong)) == 0"
				message:    May
				says:       "'the alerts may not go through the mail server ' + \(Wrong)[0][0].?smarthost.orValue('') + ': ' + \(json.Marshal(May))"
			},
			for KIND, F in {webhook: "!has(c.urlSecret)", slack: "false", pagerduty: "false"} if len(Listed[KIND]) == 0 {
				expression: (All & {kind: KIND, "F": F}).out
				message: "spec.receivers[].\(Kinds[KIND]) is not open for alerts on this cluster yet"
			},
			{
				expression: (All & {kind: "webhook", F: "has(c.url) != has(c.urlSecret) && (!has(c.maxAlerts) || c.maxAlerts >= 0)"}).out
				message: "spec.receivers[].webhookConfigs[] has to have either url or urlSecret, and maxAlerts may be 0 to 100"
			},
			{
				expression: (All & {kind: "slack", F: "!has(c.channel) || c.channel.matches('^[#@]?[-._A-Za-z0-9]{1,80}$')"}).out
				message: "spec.receivers[].slackConfigs[].channel has to be the name of a channel"
			},
			{
				expression: (All & {kind: "email", F: "c.?to.orValue('').matches('^\(Address)(, ?\(Address)){0,4}$') && c.?from.orValue('').matches('^\(Address)$') && (!has(c.authUsername) || c.authUsername.matches('^[A-Za-z0-9._%+=@-]{1,200}$')) && has(c.authUsername) == has(c.authPassword)"}).out
				message: "spec.receivers[].emailConfigs[].to may be at most 5 email addresses and from one, with authUsername and authPassword together or neither"
			},
			{
				expression: "size(\(Receivers)) <= 5 && \(Receivers).all(r, r.name.matches('^[A-Za-z0-9]([-._A-Za-z0-9]{0,61}[A-Za-z0-9])?$') && [\(strings.Join([for _, F in Kinds {"r.?\(F)"}], ", "))].all(l, size(l.orValue([])) <= 2))"
				message:    "spec.receivers may have at most 5 entries, each with a name of letters, digits, - . and _, and at most 2 configurations of a kind"
			},
			{
				let Keys = strings.Join([for F in ["r.?webhookConfigs.orValue([]).map(c, c.?urlSecret)", "r.?webhookConfigs.orValue([]).map(c, c.?httpConfig.?authorization.?credentials)", "r.?slackConfigs.orValue([]).map(c, c.?apiURL)", "r.?pagerdutyConfigs.orValue([]).map(c, c.?routingKey)", "r.?emailConfigs.orValue([]).map(c, c.?authPassword)"] {F}], ", ")
				expression: "\(Receivers).all(r, [\(Keys)].all(l, l.all(s, !s.hasValue() || s.?key.orValue('').matches('^[-._A-Za-z0-9]{1,100}$'))))"
				message:    "each reference to the Secret \(A.receiverSecret) has to have the key in it"
			},
		], [
			{
				expression: "size(\(Route).?routes.orValue([])) <= 10"
				message:    "spec.route.routes may have at most 10 entries"
			},
			{
				expression: "\(Routes).all(r, type(r) == map && (!has(r.receiver) || \(Receivers).exists(c, c.name == r.receiver)))"
				message:    "spec.route.receiver, and the one of each entry of spec.route.routes, has to be the name of one of spec.receivers"
			},
			{
				expression: "\(Routes).all(r, [r.?groupBy.orValue([])].all(g, size(g) <= 10 && g.all(l, l.matches('^\(Label)$')) && g.all(l, g.exists_one(m, m == l))))"
				message:    "groupBy of a route may have at most 10 names of labels, each once"
			},
			{
				expression: "\(Routes).all(r, [r.?groupWait, r.?groupInterval, r.?repeatInterval].all(d, d.orValue('1m').matches('\(Duration)')))"
				message:    "groupWait, groupInterval and repeatInterval of a route may be 1s to 99h, or 1d to 7d, with one unit"
			},
			{
				// A regular expression can take seconds for one alert, and few workers
				// sort the alerts of all. A list of texts takes none.
				expression: "\(Routes).all(r, size(r.?matchers.orValue([])) <= 5 && r.?matchers.orValue([]).all(m, m.name.matches('^\(Label)$') && type(m.?value.orValue('')) == string && size(m.?value.orValue('')) <= 200 && (m.?matchType.orValue('=') in ['=', '!='] || m.matchType in ['=~', '!~'] && m.?value.orValue('').matches('^[-A-Za-z0-9_./:@ |]*$'))))"
				message:    "matchers of a route may have at most 5 entries, each with the name of a label, a value of at most 200 characters, and a matchType of =, !=, =~ or !~, the last two with texts of letters, digits and -_./:@ and | between them"
			},
		]])
	}
}
