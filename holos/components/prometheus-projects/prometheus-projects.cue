package holos

import (
	"list"
	"strings"
)

// prometheus-projects is the Prometheus of the projects (Monitoring.projects,
// components/monitoring.cue; the See_What_Runs planning project,
// metrics-of-a-project). The operator of kube-prometheus-stack runs it from the
// Prometheus object here, apart from the platform's own, so that nothing a project
// writes reaches what the platform team relies on.
//
// Every series and every rule in it has its project in the label holos_project, and
// no project can write that label. A series comes in one of three ways:
//
//   - Scraped. A project writes a ServiceMonitor or a PodMonitor in its own
//     namespace. The operator sets the label to the namespace, as the last thing it
//     does with the target and with each sample (enforcedNamespaceLabel), and
//     ignores a monitor's choice of another namespace.
//   - Sent. An app sends metrics to the door (Monitoring.gateway), which writes the
//     project from the app's token and passes them on here. The door alone may.
//   - From the platform. What the platform measures of the projects' pods and apps
//     is copied from its Prometheus, and what each app used of a model is read from
//     the model gateway (ScrapeConfig, below). These two are not held to the label of
//     their own namespace (excludedFromEnforcement) and set it from what the
//     platform wrote.
//
// It has no sign-in and answers whoever reaches it with every project's metrics,
// so it has no route, and three programs may reach it: the reader, which puts the
// project in each query (TelemetryReader), the door, which writes, and the
// platform's Prometheus, which reads how it does. It scrapes as itself in the mesh, and each
// project lets it in (ProjectCallers.metrics).
//
// All projects share it, so what one may ask of it is limited: the objects by the
// claim's quota (Cluster.claimQuota), and what is in one by the rules below. An app
// that sends has no limit of its own on its series: Prometheus has none for what
// is written to it. The alerts name a project that sends far too many, and
// Cluster.monitoring.projects.stopped shuts it off.
let M = Monitoring
let P = M.projects
let NS = P.namespace
let S = Cluster.monitoring.projects

// A project's monitors are scraped and its rules run this often, and never more
// often than Shortest says.
let Interval = "60s"
let Shortest = {
	words: "30s"
	is:    "^([3-9][0-9]|[1-9][0-9]{2})s$|^[1-9][0-9]?m$|^1h$"
}

// Limits are the most that one target may give, and what holds where a monitor says
// nothing. The API server holds a project to them (Rules), and not the operator's
// enforced limits, which would hold the platform's own two sources too.
let Limits = {
	sampleLimit:           2000
	targetLimit:           10
	labelLimit:            40
	labelNameLengthLimit:  200
	labelValueLengthLimit: 1024
}

// Pods are the platform's metrics that are copied, each from the namespaces that are
// not the platform's: what a pod uses, how it does, its volumes and quota, and how the
// backups of its databases stand (Capabilities.backups.state).
let Pods = list.Concat([[for N in [
	"cpu_usage_seconds_total",
	"memory_working_set_bytes",
	"memory_rss",
	"oom_events_total",
	"network_receive_bytes_total",
	"network_transmit_bytes_total",
] {"container_\(N)"}], [for N in [
	"pod_info",
	"pod_owner",
	"pod_status_phase",
	"pod_status_ready",
	"pod_container_info",
	"pod_container_status_ready",
	"pod_container_status_running",
	"pod_container_status_restarts_total",
	"pod_container_status_waiting_reason",
	"pod_container_status_terminated_reason",
	"pod_container_status_last_terminated_reason",
	"pod_container_resource_requests",
	"pod_container_resource_limits",
	"deployment_spec_replicas",
	"deployment_status_replicas",
	"deployment_status_replicas_available",
	"statefulset_replicas",
	"statefulset_status_replicas",
	"statefulset_status_replicas_ready",
	"job_status_active",
	"job_status_failed",
	"job_status_succeeded",
	"cronjob_status_last_successful_time",
	"horizontalpodautoscaler_spec_max_replicas",
	"horizontalpodautoscaler_status_current_replicas",
	"persistentvolumeclaim_status_phase",
	"persistentvolumeclaim_resource_requests_storage_bytes",
	"resourcequota",
] {"kube_\(N)"}], [for N in ["used", "capacity", "available"] {"kubelet_volume_stats_\(N)_bytes"}], [
	if Capabilities.backups.enabled for N in ["since", "copied", "archived"] {Capabilities.backups.state[N]},
]])

// Apps are those of the apps on Agent Substrate, which Substrate counts for each
// template, under the project's atespace: requests and how long they took, crashes,
// CPU and memory.
let Apps = [
	"atenet_router_route_duration_seconds_bucket",
	"atenet_router_route_duration_seconds_sum",
	"atenet_router_route_duration_seconds_count",
	"ate_actor_crashes_total",
	"ate_actor_stats_cpu_time_seconds_total",
	"ate_actor_stats_memory_usage_bytes",
	"ate_actor_stats_memory_working_set_bytes",
	"ate_actor_stats_sampled_actors",
]
let Named = {in: [...string], out: "__name__=~\"\(strings.Join(in, "|"))\""}

// Projects selects the namespaces of projects. Their label is one that the platform
// writes, also on a namespace of its own, which has another's name in it.
_Projects: {matchExpressions: [
	{key: "holos.run/project", operator: "Exists"},
	{key: "kubernetes.io/metadata.name", operator: "NotIn", values: list.Concat([M.namespaces, S.stopped])},
]}

// Endpoint are the fields of one endpoint of a monitor that a project may set, and
// Monitor those beside the endpoints. What is not here is refused. A relabeling
// could aim the scrape at another project's pod, and a proxy or a redirect could
// send it there, with the identity that each project lets in, and without
// filterRunning so could a finished pod, whose address another pod may have now. A
// field that names a Secret or a file reads it with the operator's rights or in
// Prometheus's own pod.
let Endpoint = {in: string, out: [for F in [
	"port",
	"targetPort",
	"path",
	"params",
	"scheme",
	"interval",
	"scrapeTimeout",
	"honorLabels",
	"tlsConfig.insecureSkipVerify",
	"tlsConfig.serverName",
	"metricRelabelings",
] {"\(in)[].\(F)"}]}
let Monitor = [for F in ["selector", "jobLabel", "podTargetLabels", "fallbackScrapeProtocol"] {"spec.\(F)"}]

// Key is the key of a label of a Kubernetes object, Label a label of a metric, and
// Port the name of a port.
let Key = "^[A-Za-z0-9][-A-Za-z0-9_./]{0,199}$"
let Label = "^[A-Za-z_][A-Za-z0-9_]{0,99}$"
let Port = "^[A-Za-z0-9]([-A-Za-z0-9]{0,61}[A-Za-z0-9])?$"

// MonitorRules hold a monitor to more than the operator does. All projects have one
// configuration, in one Secret. Prometheus refuses all of it for one value that it
// cannot read, and the operator passes some of those on: a port or an interval that
// is no such thing, and a label with no name. And it cannot write the Secret at all
// when that is over 1 MiB. So each text and each list has a limit too.
let MonitorRules = {
	endpoints: string
	more: [...string]
	let Each = "dyn(object).spec.?\(endpoints).orValue([])"
	rules: {
		version: "v1"
		allowed: list.Concat([Monitor, (Endpoint & {in: "spec.\(endpoints)"}).out, more])
		required: ["spec.\(endpoints)[].followRedirects"]
		values: "spec.\(endpoints)[].followRedirects": [false]
		most: {for K, V in Limits {"spec.\(K)": V}}
		checks: [{
			expression: "size(\(Each)) <= 3"
			message:    "spec.\(endpoints) may have at most 3 entries"
		}, {
			expression: "\(Each).all(e, !has(e.interval) || e.interval.matches('\(Shortest.is)'))"
			message:    "spec.\(endpoints)[].interval may be \(Shortest.words) or more, such as 30s, 5m or 1h"
		}, {
			expression: "\(Each).all(e, !has(e.scrapeTimeout) || e.scrapeTimeout.matches('^[1-9][0-9]?s$'))"
			message:    "spec.\(endpoints)[].scrapeTimeout may be 1s to 99s"
		}, {
			expression: "\(Each).all(e, (!has(e.port) || e.port.matches('\(Port)')) && (!has(e.targetPort) || type(e.targetPort) == int || string(e.targetPort).matches('\(Port)')))"
			message:    "spec.\(endpoints)[].port and targetPort must be the name of a port"
		}, {
			expression: "\(Each).all(e, size(e.?path.orValue('')) <= 500 && size(e.?tlsConfig.?serverName.orValue('')) <= 253 && size(e.?params.orValue({})) <= 5 && e.?params.orValue({}).all(k, size(k) <= 100 && size(e.params[k]) <= 5 && e.params[k].all(v, size(v) <= 200)))"
			message:    "spec.\(endpoints)[] may have a path of at most 500 characters, and 5 params with at most 5 values of 200 characters in each"
		}, {
			expression: "\(Each).all(e, size(e.?metricRelabelings.orValue([])) <= 10 && e.?metricRelabelings.orValue([]).all(r, size(r.?sourceLabels.orValue([])) <= 5 && r.?sourceLabels.orValue([]).all(l, l.matches('\(Label)')) && (!has(r.targetLabel) || r.targetLabel.matches('\(Label)')) && size(r.?regex.orValue('')) <= 500 && size(r.?replacement.orValue('')) <= 200 && size(r.?separator.orValue('')) <= 10))"
			message:    "spec.\(endpoints)[].metricRelabelings may have at most 10 entries, each with at most 5 sourceLabels, a regex of 500 characters and a replacement of 200, and sourceLabels and targetLabel must be names of labels"
		}, {
			expression: "dyn(object).spec.?jobLabel.orValue('a').matches('\(Key)') && [dyn(object).spec.?podTargetLabels.orValue([]), dyn(object).spec.?targetLabels.orValue([])].all(s, size(s) <= 10 && s.all(l, l.matches('\(Key)')))"
			message:    "spec.jobLabel, podTargetLabels and targetLabels must be keys of labels, at most 10 in each list"
		}, {
			expression: "[dyn(object).spec.?selector.?matchLabels.orValue({})].all(m, size(m) <= 10 && m.all(k, size(k) <= 317 && size(m[k]) <= 63)) && [dyn(object).spec.?selector.?matchExpressions.orValue([])].all(m, size(m) <= 10 && m.all(e, size(e.key) <= 317 && size(e.?values.orValue([])) <= 10 && e.?values.orValue([]).all(v, size(v) <= 63)))"
			message:    "spec.selector may have at most 10 matchLabels and 10 matchExpressions, with at most 10 values in each"
		}]
	}
}

// A label or an annotation of a rule is a template of Prometheus. Its function query
// runs any PromQL, with no project in it, and a loop, a variable or a template in a
// template can make a text that fills the memory. So a template may only write a
// value or a label, and pass it through the functions here. A { that opens none is
// plain text.
let Template = {
	value:    #"(\$value|\.Value|(\$l|\.L)abels\.[A-Za-z_]\w*)"#
	function: #"(humanize(1024|Duration|Percentage|Timestamp)?|title|toUpper|toLower|strip(Port|Domain)|printf +"[^"%{}\\]*%(\.\d)?[dfgqsv](%%)?[^"%{}\\]*")"#
	is:       #"^([^{]|\{[^{]|\{\{(- )?\s*(\#(function)\s+)?\#(value)(\s*\|\s*\#(function))*\s*( -)?\}\})*\{?$"#
	in:       string
	out:      "size(\(in)) <= 10 && \(in).all(k, size(\(in)[k]) <= 1000 && (!\(in)[k].contains('{{') || \(in)[k].matches(r'''\(is)''')))"
}

holos: spec: tasks: {if P.enabled {(#ResourcesTasks & {
	resources: {
		// kube-prometheus-stack has the namespace and the operator's rights in it.
		ServiceAccount: (P.object): metadata: namespace: NS

		// The targets, which the API server lists: the pods, and the Services and
		// EndpointSlices by which a ServiceMonitor finds them. In every namespace,
		// since projects come and go.
		ClusterRole: (P.object): rules: [{
			apiGroups: [""]
			resources: ["pods", "services"]
			verbs: ["get", "list", "watch"]
		}, {
			apiGroups: ["discovery.k8s.io"]
			resources: ["endpointslices"]
			verbs: ["get", "list", "watch"]
		}]
		ClusterRoleBinding: (P.object): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: P.object}
			subjects: [{kind: "ServiceAccount", name: P.object, namespace: NS}]
		}

		// Prometheus reads the files again at each connection.
		Certificate: (P.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][P.certificate]
				secretName: P.secret
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		Prometheus: (P.name): {
			metadata: namespace: NS
			spec: {
				let I = M.images.prometheus
				image:       "quay.io/prometheus/prometheus:\(I.tag)@sha256:\(I.sha)"
				version:     I.tag
				replicas:    1
				externalUrl: "https://\(P.host):\(P.port)"
				externalLabels: cluster: Cluster.name

				serviceAccountName: P.object
				// In the mesh, its pod alone, so that a project's policy can name it
				// and no answer crosses the network in plain text.
				podMetadata: labels: Istio.ambient
				securityContext: {
					runAsNonRoot: true
					runAsUser:    1000
					runAsGroup:   2000
					fsGroup:      2000
					seccompProfile: type: "RuntimeDefault"
				}
				resources: {
					requests: {cpu: "100m", memory: S.memory.request}
					limits: memory: S.memory.limit
				}
				storage: volumeClaimTemplate: spec: {
					storageClassName: Storage.defaultClass
					accessModes: ["ReadWriteOnce"]
					resources: requests: storage: S.volumeSize
				}
				retention:     "\(S.retentionDays)d"
				retentionSize: P.retentionSize

				web: tlsConfig: {
					cert: secret: {name: P.secret, key: "tls.crt"}
					keySecret: {name: P.secret, key: "tls.key"}
					minVersion: "TLS13"
				}

				// What a project writes. The label is the operator's to set, a
				// monitor finds targets in its own namespace alone, and none reads
				// a file of this pod.
				enforcedNamespaceLabel:   P.label
				ignoreNamespaceSelectors: true
				arbitraryFSAccessThroughSMs: deny: true
				for KIND in ["serviceMonitor", "podMonitor"] {
					"\(KIND)Selector": {}
					"\(KIND)NamespaceSelector": _Projects
				}

				// The platform's rules for every project are in this namespace,
				// which has no project's label. So this one selector takes each
				// namespace but the platform's others.
				ruleNamespaceSelector: matchExpressions: [{
					key:      "kubernetes.io/metadata.name"
					operator: "NotIn"
					values: list.Concat([[for N in M.namespaces if N != NS {N}], S.stopped])
				}]
				ruleSelector: matchExpressions: [{key: "prometheus", operator: "NotIn", values: [M.name]}]
				serviceDiscoveryRole: "EndpointSlice"
				// A project's clock is its own.
				overrideHonorTimestamps: true
				scrapeInterval:          Interval
				evaluationInterval:      Interval
				Limits
				bodySizeLimit:      "10MB"
				keepDroppedTargets: 10

				// What the platform copies.
				scrapeConfigSelector: matchLabels: prometheus:                             P.name
				scrapeConfigNamespaceSelector: matchLabels: "kubernetes.io/metadata.name": NS
				excludedFromEnforcement: [
					for N in Copies {resource: "scrapeconfigs", namespace: NS, name: N},
					{resource: "prometheusrules", namespace: NS, name: _Alerts.defaults},
				]

				// Its alerts go to the Alertmanager of the projects, which sorts them
				// by the label namespace. A project can write that one in a rule, so
				// the project is written over it here, as the last thing done with
				// an alert.
				alerting: alertmanagers: [{
					namespace: NS
					name:      P.alerts.object
					port:      "web"
					scheme:    "https"
					tlsConfig: {
						ca: configMap: {name: PrivateCA.bundle, key: PrivateCA.bundleKey}
						serverName: P.alerts.host
					}
					alertRelabelings: [
						{regex: "prometheus", action: "labeldrop"},
						{sourceLabels: [P.label], targetLabel: "namespace"},
					]
				}]

				// What the door sends. Its two pods send at the same time, and try
				// again, so a sample can come after a later one.
				enableRemoteWriteReceiver: true
				tsdb: outOfOrderTimeWindow: "10m"

				// No query of a project's may take the memory of the others.
				query: {
					maxConcurrency: 10
					maxSamples:     2000000
					timeout:        "15s"
				}
			}
		}

		// The metrics that the platform's Prometheus has of the projects. It
		// measured them, so its labels are kept, and the project is the namespace
		// or the atespace. The labels that say which of the platform's programs
		// answered go, but for the program on Substrate that counted, which keeps
		// two counts of one app apart.
		ScrapeConfig: platform: {
			metadata: {
				namespace: NS
				labels: prometheus: P.name
			}
			spec: {
				staticConfigs: [{targets: ["\(M.name)-prometheus.\(M.namespace).svc:9090"]}]
				metricsPath: "/federate"
				params: "match[]": [
					"{\((Named & {in: Pods}).out),namespace!=\"\",namespace!~\"\(M.pattern)\"}",
					if Takes.substrate {"{\((Named & {in: Apps}).out),ate_template_atespace!=\"\",ate_template_atespace!~\"unknown|\(M.pattern)\"}"},
				]
				honorLabels:     true
				honorTimestamps: false
				scrapeInterval:  Interval
				scrapeTimeout:   "30s"
				sampleLimit:     100000
				bodySizeLimit:   "100MB"
				metricRelabelings: [
					{sourceLabels: ["namespace"], targetLabel: P.label},
					{regex: "instance|endpoint|service|metrics_path|id|cluster|prometheus|prometheus_replica|otel_scope_.*", action: "labeldrop"},
					if Takes.substrate for R in [
						{sourceLabels: ["ate_template_atespace"], regex: "(.+)", targetLabel: P.label},
						// The app, by the name that its logs have. Substrate's
						// template has a hash of what it runs after the name.
						{sourceLabels: ["ate_template_name"], regex: "(.+)", targetLabel: "service_name"},
						{sourceLabels: ["ate_template_name"], regex: "(?:workload-)?(.+)-(?:[0-9a-f]{10}|[0-9a-f]{12})", targetLabel: "service_name"},
						{sourceLabels: ["ate_template_name", "pod"], regex: ".+;(.+)", targetLabel: "instance"},
						for L in ["namespace", "pod", "container"] {sourceLabels: ["ate_template_name"], regex: ".+", targetLabel: L, replacement: ""},
					] {R},
				]
			}
		}

		// What each app and agent used of a model. The gateway writes the project
		// and the app from the caller's token.
		if AgentGateway.enabled {
			ScrapeConfig: "model-gateway": {
				metadata: {
					namespace: NS
					labels: prometheus: P.name
				}
				spec: {
					kubernetesSDConfigs: [{role: "Pod", namespaces: names: [AgentGateway.namespace]}]
					relabelings: [
						{sourceLabels: ["__meta_kubernetes_pod_container_port_name"], regex: "metrics", action: "keep"},
						{sourceLabels: ["__meta_kubernetes_pod_name"], targetLabel: "instance"},
					]
					jobName:        AgentGateway.name
					honorLabels:    true
					scrapeInterval: Interval
					metricRelabelings: [
						{sourceLabels: [P.label], regex: ".+", action: "keep"},
						{sourceLabels: ["client_service_name"], targetLabel: "service_name"},
						{regex: "client_service_name|bind|gateway|listener|route|route_rule", action: "labeldrop"},
					]
				}
			}
		}

		Service: (P.object): {
			metadata: {
				namespace: NS
				labels: "app.kubernetes.io/name": P.object
			}
			spec: {
				selector: P.labels
				ports: [{name: "web", port: P.port, targetPort: "web"}]
			}
		}

		// In the mesh the door alone may connect. The reader and the platform's
		// Prometheus are outside it, so they have no identity, and the NetworkPolicy
		// says which pods they are.
		AuthorizationPolicy: (P.object): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: P.labels
				action: "ALLOW"
				rules: [
					for FROM in [{principals: [M.gateway.principal]}, {notPrincipals: ["*"]}] {
						from: [{source: FROM}]
						to: [{operation: ports: ["\(P.port)"]}]
					},
				]
			}
		}
		NetworkPolicy: "default-deny-ingress": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
			}
		}
		NetworkPolicy: (P.object): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: P.labels
				policyTypes: ["Ingress"]
				ingress: [{
					// The mesh, HBONE. ztunnel then holds the caller to the policy above.
					ports: [{protocol: "TCP", port: 15008}]
				}, {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": TelemetryReader.namespace
						podSelector: matchLabels: TelemetryReader.labels
					}, {
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": M.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}]
					ports: [{protocol: "TCP", port: "web"}]
				}]
			}
		}

		// How it does, for the platform's Prometheus.
		ServiceMonitor: (P.object): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: "app.kubernetes.io/name": P.object
				endpoints: [{
					port:     "web"
					scheme:   "https"
					interval: "30s"
					tlsConfig: {
						caFile:     M.caFile
						serverName: P.host
					}
				}, {
					// What each target of a project gave, for ProjectScrapesManyMetrics:
					// two numbers for each target.
					port:        "web"
					scheme:      "https"
					interval:    "30s"
					path:        "/federate"
					honorLabels: false
					params: "match[]": ["{__name__=~\"scrape_samples_post_metric_relabeling|scrape_series_added\",\(P.label)!=\"\"}"]
					relabelings: [{targetLabel: "job", replacement: "\(P.object)-targets"}]
					tlsConfig: {
						caFile:     M.caFile
						serverName: P.host
					}
				}]
			}
		}
		PrometheusRule: (P.object): {
			metadata: {
				namespace: NS
				labels: prometheus: M.name
			}
			spec: groups: [{
				name: P.object
				let Job = "job=\"\(P.object)\""
				let Targets = "job=\"\(P.object)-targets\""
				rules: [{
					alert: "ProjectMetricsDown"
					expr:  "absent(up{\(Job)} == 1)"
					for:   "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "The metrics of the projects are not kept."
						description: "The Prometheus of the projects has not answered for 10 minutes. No project can read its metrics, and what the apps send is lost after a while."
					}
				}, {
					alert: "ProjectMetricsConfigRefused"
					expr:  "prometheus_config_last_reload_successful{\(Job)} == 0"
					for:   "10m"
					labels: severity: "warning"
					annotations: {
						summary:     "The Prometheus of the projects does not load its configuration."
						description: "It runs with the last one that worked, so no new monitor or rule of any project has an effect. Its log names the fault."
					}
				}, {
					alert: "ProjectMetricsTooMany"
					expr:  "prometheus_tsdb_head_series{\(Job)} > \(P.many)"
					for:   "5m"
					labels: severity: "warning"
					annotations: {
						summary:     "The Prometheus of the projects holds many series."
						description: "It holds {{ $value | humanize }} series, and its memory is for about twice \(P.many). Find the project that has the most, and give Prometheus more memory or stop that project's metrics (monitoring.projects, clusters.cue)."
					}
				}, {
					alert: "ProjectScrapesManyMetrics"
					expr:  "sum by (\(P.label)) (scrape_samples_post_metric_relabeling{\(Targets)}) > \(P.sent) or sum by (\(P.label)) (avg_over_time(scrape_series_added{\(Targets)}[10m])) > \(P.added)"
					for:   "5m"
					labels: severity: "warning"
					annotations: {
						summary:     "The monitors of a project give very many metrics."
						description: "The targets of {{ $labels.\(P.label) }} give more than \(P.sent) series, or more than \(P.added) new ones in each scrape. Ask its owners, or stop them (monitoring.projects.stopped, clusters.cue) before they fill the memory that all projects share."
					}
				}, {
					alert: "ProjectSendsManyMetrics"
					expr:  "sum by (\(P.label)) (rate(telemetry_received_datapoints_total[10m])) * 60 > \(P.sent)"
					for:   "15m"
					labels: severity: "warning"
					annotations: {
						summary:     "A project sends very many metrics."
						description: "The apps of {{ $labels.\(P.label) }} send {{ $value | humanize }} data points a minute, about as many as their series. Ask its owners, or stop them (monitoring.projects.stopped, clusters.cue) before they fill the memory that all projects share."
					}
				}]
			}]
		}

		// The Alertmanager of the projects (alerts.cue).
		_Alerts.resources

		// What a project may write in these kinds.
		(#CapabilityAdmission & {
			capability: TelemetryReader.capability
			resources: [
				for R in P.kinds {group: P.group, resource: R},
				if Perses.enabled {group: Perses.group, resource: Perses.kinds.PersesDashboard},
			]
			contact: Cluster.providers.holosAPI.capabilities[capability].contact
			rules: {
				// A dashboard asks the data sources that the platform makes in each
				// project, which add the project to each query (Perses,
				// components/perses.cue). One with a data source of its own could send a
				// viewer's token elsewhere, and Perses refuses it too. All projects share
				// one Perses, so a dashboard has a limit to its size.
				if Perses.enabled {
					"\(Perses.kinds.PersesDashboard).\(Perses.group)": {
						version: Perses.version
						allowed: ["spec.config"]
						refused: ["spec.config.datasources"]
						required: ["spec.config"]
						checks: [{
							expression: "size(dyn(object).spec.?config.?panels.orValue({})) <= 60 && size(dyn(object).spec.?config.?variables.orValue([])) <= 20 && size(dyn(object).spec.?config.?layouts.orValue([])) <= 30 && size(dyn(object).spec.?config.?annotations.orValue([])) <= 10"
							message:    "spec.config may have at most 60 panels, 20 variables, 30 layouts and 10 annotations"
						}, {
							expression: "dyn(object).spec.?config.?panels.orValue({}).all(k, size(dyn(object).spec.config.panels[k].?spec.?queries.orValue([])) <= 10 && size(dyn(object).spec.config.panels[k].?spec.?annotations.orValue([])) <= 10)"
							message:    "spec.config.panels[].spec.queries and annotations may have at most 10 entries each"
						}]
					}
				}
				"\(P.kinds.ServiceMonitor).\(P.group)": (MonitorRules & {endpoints: "endpoints", more: ["spec.targetLabels"]}).rules
				"\(P.kinds.PodMonitor).\(P.group)": (MonitorRules & {endpoints: "podMetricsEndpoints", more: ["spec.podMetricsEndpoints[].portNumber"]}).rules
				"\(P.kinds.AlertmanagerConfig).\(P.group)": _Alerts.rules
				"\(P.kinds.PrometheusRule).\(P.group)": {
					version: "v1"
					allowed: [for F in ["name", "interval", "labels", "limit", "rules[].record", "rules[].alert", "rules[].expr", "rules[].for", "rules[].keep_firing_for", "rules[].labels", "rules[].annotations"] {"spec.groups[].\(F)"}]
					// All alerts are in the memory of the one Alertmanager. limit is for
					// each rule, so what counts is the sum of the group's.
					checks: [{
						expression: "dyn(object).spec.?groups.orValue([]).all(g, size(g.?rules.orValue([]).filter(r, has(r.alert))) * int(g.?limit.orValue(0)) <= 200)"
						message:    "spec.groups[].limit, times the number of alerts in the group, may be at most 200"
					}, {
						expression: "size(dyn(object).spec.?groups.orValue([])) <= 5 && dyn(object).spec.?groups.orValue([]).all(g, size(g.?rules.orValue([])) <= 20)"
						message:    "spec.groups may have at most 5 entries, with at most 20 rules in each"
					}, {
						expression: "dyn(object).spec.?groups.orValue([]).all(g, !has(g.interval) || g.interval.matches('\(Shortest.is)'))"
						message:    "spec.groups[].interval may be \(Shortest.words) or more, such as 30s, 5m or 1h"
					}, {
						expression: "dyn(object).spec.?groups.orValue([]).all(g, g.?limit.orValue(0) >= 1 && g.limit <= 1000)"
						message:    "spec.groups[].limit is required, and may be 1 to 1000: the most series or alerts that one rule may make"
					}, for F, X in {
						"spec.groups[].labels":              "[g.?labels.orValue({})].all(m, \((Template & {in: "m"}).out))"
						"spec.groups[].rules[].labels":      "g.?rules.orValue([]).all(r, [r.?labels.orValue({})].all(m, \((Template & {in: "m"}).out)))"
						"spec.groups[].rules[].annotations": "g.?rules.orValue([]).all(r, [r.?annotations.orValue({})].all(m, \((Template & {in: "m"}).out)))"
					} {
						expression: "dyn(object).spec.?groups.orValue([]).all(g, \(X))"
						message:    "\(F) may have at most 10 entries of 1000 characters, and a template in one may only write $value or $labels.<name>, through printf with one verb, a humanize function, title, toUpper, toLower, stripPort or stripDomain"
					}]
				}
			}
		}).out
	}
}).tasks
}}

// Copies are the names of the ScrapeConfigs.
let Copies = ["platform", "alerts", if AgentGateway.enabled {"model-gateway"}]
