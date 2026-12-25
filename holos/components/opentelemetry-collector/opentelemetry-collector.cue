package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"strings"
)

// opentelemetry-collector reads the log of every pod, on every node, and sends
// each record to the store with the project and the app that it belongs to
// (Monitoring.logs, components/monitoring.cue). An app on Agent Substrate is
// not a pod: the log of the worker pod that runs it has its lines beside those
// of other projects' apps, and is gone when the app moves or the worker does.
//
// Whose a record is, a reader of the logs later relies on, so the rules are:
//
//   - In Substrate's namespaces the project is ate.atespace and the app
//     ate.actor.name, or for a session of a kagent agent, the agent that
//     ate.template.name names. The worker writes them, in a group of its own on
//     each line of an app, over whatever the app put there, and at the top of
//     its own records. The top is read only where there is no group, since a
//     line of an app always has one.
//   - In the namespace of a shared service (Monitoring.logs.sharedServices),
//     the project is the holos.project of the service's JSON line.
//   - In the ingress Gateway's namespace it is the project whose name was
//     called, by the host of the Gateway's JSON line (Monitoring.logs.gateway).
//     The record says who was refused at that project's names and at no other's.
//   - A connection that ztunnel refused is the called project's, by the namespace
//     of the pod that was called (Monitoring.logs.ztunnel). ztunnel has it from
//     istiod, and its other lines stay the platform's.
//   - Anywhere else it is the namespace, when that is a claimed project's: its
//     label holos.run/project is its own name. The text of the line is not read
//     for it.
//   - Every other record has no holos.project. It is the platform's.
//
// The container runtime cuts a line of more than 16 KiB into parts, and an app
// can choose where the cuts fall, so that a part on its own looks like a record
// of another project. So the text of a record is read only when its last part
// is there (logtag is F): what comes before the last part has the outer
// object's end missing, and what comes after a missing first part has it left
// over, and neither parses.
let L = Monitoring.logs
let C = L.collector
let NS = C.namespace
let CA = "/etc/private-ca"
let Conf = "/etc/opentelemetry-collector"
let State = "/var/lib/opentelemetry-collector"
let PodLogs = "/var/log/pods"

// Name is a project's or an atespace's name, a DNS label.
let Name = "^[a-z0-9]([-a-z0-9]*[a-z0-9])?$$"

// In are statements that set a flag of a record, KEY, when its namespace is one
// of NAMES.
let In = {
	KEY: string
	NAMES: [...string]
	out: [for N in NAMES {"set(log.cache[\"\(KEY)\"], true) where resource.attributes[\"k8s.namespace.name\"] == \(json.Marshal(N))"}]
}
let InSubstrate = "log.cache[\"substrate\"] == true"
let InShared = "log.cache[\"shared\"] == true"

// Host is the host of a line of the ingress Gateway's log, in lower case and
// without its port. Projects are statements that give the record the project in
// whose zone the host is, the more specific zones first. A name is taken only
// with a label before the project's, which is what the project gives out.
let Host = "log.cache[\"host\"]"
let Projects = [
	"set(\(Host), ConvertCase(\(Line)[\"host\"], \"lower\")) where resource.attributes[\"k8s.namespace.name\"] == \"\(L.gateway.namespace)\" and IsString(\(Line)[\"requestID\"]) and IsString(\(Line)[\"host\"])",
	"replace_pattern(\(Host), \":[0-9]+$$\", \"\") where \(Host) != nil",
	for Z in L.gateway.zones {(#Zone & {zone: Z}).out},
	(#Zone & {zone: L.gateway.domain}).out + " and not IsMatch(\(Host), \"[.](\(strings.Join(L.gateway.notProjects, "|")))[.]\(strings.Replace(L.gateway.domain, ".", "[.]", -1))$$\")",
]
let #Zone = {
	zone: string
	let Z = strings.Replace(zone, ".", "[.]", -1)
	let P = "^.+[.](?P<project>[a-z0-9]([-a-z0-9]*[a-z0-9])?)[.]\(Z)$$"
	out: "set(log.attributes[\"holos.project\"], ExtractPatterns(\(Host), \"\(P)\")[\"project\"]) where \(Host) != nil and log.attributes[\"holos.project\"] == nil and IsMatch(\(Host), \"\(P)\")"
}

// Refused are statements that give a line of ztunnel about a connection that a
// policy refused the project that was called. ztunnel writes the names of pods and
// Services in quotes, and none of them can hold a quote or a space.
let Called = "log.cache[\"called\"]"
let Refused = [
	#"set(\#(Called), ExtractPatterns(log.body, "\#(RefusedLine)")["project"]) where resource.attributes["k8s.namespace.name"] == "\#(L.ztunnel.namespace)" and IsMatch(resource.attributes["k8s.pod.name"], "^\#(L.ztunnel.name)-") and IsMatch(log.body, "\#(RefusedLine)")"#,
	#"set(log.attributes["holos.project"], \#(Called)) where \#(Called) != nil and not IsMatch(\#(Called), "^(\#(Monitoring.pattern))$$")"#,
]
let RefusedLine = #"^[^ ]+[[:space:]]error[[:space:]]access[[:space:]]connection complete[[:space:]].* dst[.]namespace=\"(?P<project>[a-z0-9]([-a-z0-9]*[a-z0-9])?)\" .*direction=\"inbound\" .*error=\"connection closed due to policy rejection: "#

// Wrapped is a line of an app, or a record about one, that the worker wrote with
// a group of labels.
let Wrapped = "log.cache[\"wrapped\"] == true"

// AppName turns the actor's name in service.name back into the name of the
// Workload that people know (Monitoring.logs.cutName). A shared service writes that
// name itself, and a second turn would take workload- off a Workload whose own name
// begins with it.
let App = "log.attributes[\"service.name\"]"
let AppName = "replace_pattern(\(App), \"^workload-\", \"\") where \(App) != nil and not IsMatch(\(App), \"\(strings.Replace(L.cutName, "$", "$$", -1))\")"

// Session is a record of an actor that kagent made for a session.
let Session = "\(InSubstrate) and log.attributes[\"holos.project\"] != nil and log.attributes[\"ate.actor.name\"] != nil and IsMatch(log.attributes[\"ate.actor.name\"], \"^session-\")"
let Digest = "-[0-9a-f]{12}$$"

let Line = "log.cache[\"line\"]"
let Group = "\(Line)[\"labels\"]"
let IDs = "log.cache[\"ids\"]"

// Identify are the rules above. A statement that fails, such as the parse of a
// line that is not JSON, changes nothing, so a record is never given a project
// by a failure.
let Identify = [
	for S in (In & {KEY: "substrate", NAMES: L.substrateNamespaces}).out {S},
	for S in (In & {KEY: "shared", NAMES: L.sharedServices}).out {S},
	"set(\(Line), ParseJSON(log.body, parse_ints=true)) where log.attributes[\"logtag\"] == \"F\" and IsMatch(log.body, \"^\\\\{\")",

	// Agent Substrate's records. The other spelling of the group is Google
	// Cloud's.
	"set(\(Group), \(Line)[\"logging.googleapis.com/labels\"]) where \(InSubstrate) and \(Group) == nil and IsMap(\(Line)[\"logging.googleapis.com/labels\"])",
	"set(log.cache[\"wrapped\"], true) where \(InSubstrate) and IsMap(\(Group))",
	"set(\(IDs), \(Line)) where \(InSubstrate) and \(Group) == nil",
	"set(\(IDs), \(Group)) where \(Wrapped)",
	"set(log.attributes[\"holos.project\"], \(IDs)[\"ate.atespace\"]) where \(InSubstrate) and IsString(\(IDs)[\"ate.atespace\"]) and IsMatch(\(IDs)[\"ate.atespace\"], \"\(Name)\")",
	"set(log.attributes[\"service.name\"], \(IDs)[\"ate.actor.name\"]) where \(InSubstrate) and log.attributes[\"holos.project\"] != nil and IsString(\(IDs)[\"ate.actor.name\"])",
	for KEY in ["ate.actor.name", "ate.actor.uid", "ate.actor.container.name", "ate.template.name"] {
		"set(log.attributes[\"\(KEY)\"], \(IDs)[\"\(KEY)\"]) where \(InSubstrate) and IsString(\(IDs)[\"\(KEY)\"])"
	},
	// The line as the app printed it, without what the worker added.
	"set(log.attributes[\"log.iostream\"], \(Line)[\"log.iostream\"]) where \(Wrapped) and IsString(\(Line)[\"log.iostream\"])",
	"delete_matching_keys(\(Group), \"^ate[.]\") where \(Wrapped)",
	"delete_matching_keys(\(Line), \"^(time|log[.]iostream|log[.]partial|logging[.]googleapis[.]com/labels)$$\") where \(Wrapped)",
	"delete_key(\(Line), \"labels\") where \(Wrapped) and Len(\(Group)) == 0",
	"set(log.body, String(\(Line))) where \(Wrapped)",
	"set(log.body, \(Line)[\"message\"]) where \(Wrapped) and Len(\(Line)) == 1 and IsString(\(Line)[\"message\"])",

	// A shared service's.
	"set(log.attributes[\"holos.project\"], \(Line)[\"holos.project\"]) where \(InShared) and IsString(\(Line)[\"holos.project\"]) and IsMatch(\(Line)[\"holos.project\"], \"\(Name)\")",
	for KEY in ["client.service.name", "ate.actor.name"] {
		"set(log.attributes[\"\(KEY)\"], \(Line)[\"\(KEY)\"]) where \(InShared) and log.attributes[\"holos.project\"] != nil and IsString(\(Line)[\"\(KEY)\"]) and \(Line)[\"\(KEY)\"] != \"\""
	},

	// The ingress Gateway's.
	for S in Projects {S},

	// ztunnel's.
	for S in Refused {S},

	// Any other pod's.
	"set(log.attributes[\"holos.project\"], resource.attributes[\"k8s.namespace.name\"]) where not (\(InSubstrate)) and not (\(InShared)) and resource.attributes[\"namespace.project\"] == resource.attributes[\"k8s.namespace.name\"]",

	AppName,

	// kagent runs each session of an agent as an actor of its own, session-ID,
	// from the ActorTemplate AGENT-DIGEST, the digest being the first 12 of the
	// revision's (its go/core/internal/substrate/actor_template.go). The app is
	// the agent; ate.actor.name still finds the one session.
	"set(log.attributes[\"service.name\"], \(IDs)[\"ate.template.name\"]) where \(Session) and IsString(\(IDs)[\"ate.template.name\"]) and IsMatch(\(IDs)[\"ate.template.name\"], \"\(Digest)\")",
	"replace_pattern(log.attributes[\"service.name\"], \"\(Digest)\", \"\") where \(Session)",

	// What the writer of a JSON line says of it: who asked, the trace, and how
	// bad it is. None of it says whose the record is.
	"set(log.attributes[\"user.id\"], \(Line)[\"user.id\"]) where IsString(\(Line)[\"user.id\"])",
	"set(log.trace_id.string, \(Line)[\"trace_id\"]) where IsString(\(Line)[\"trace_id\"]) and IsMatch(\(Line)[\"trace_id\"], \"^[0-9a-f]{32}$$\")",
	"set(log.span_id.string, \(Line)[\"span_id\"]) where IsString(\(Line)[\"span_id\"]) and IsMatch(\(Line)[\"span_id\"], \"^[0-9a-f]{16}$$\")",
	for KEY in ["severity", "level"] {
		"set(log.severity_text, ToUpperCase(\(Line)[\"\(KEY)\"])) where IsString(\(Line)[\"\(KEY)\"]) and Len(\(Line)[\"\(KEY)\"]) <= 16"
	},
	for NUMBER, PATTERN in {
		"SEVERITY_NUMBER_DEBUG": "^(TRACE|DEBUG)"
		"SEVERITY_NUMBER_INFO":  "^(INFO|NOTICE)"
		"SEVERITY_NUMBER_WARN":  "^WARN"
		"SEVERITY_NUMBER_ERROR": "^ERR"
		"SEVERITY_NUMBER_FATAL": "^(FATAL|PANIC|CRIT|EMERG|ALERT)"
	} {
		"set(log.severity_number, \(NUMBER)) where IsMatch(log.severity_text, \"\(PATTERN)\")"
	},
	"delete_key(log.attributes, \"logtag\")",
]

// Config is the collector's configuration. $ starts a variable in it, so a
// literal one is $$.
let Config = {
	extensions: {
		health_check: endpoint: "0.0.0.0:\(C.healthPort)"
		// Where it is in each file, so that a restart goes on from there, and
		// the queue of the exporter.
		file_storage: directory: State
	}

	receivers: file_log: {
		// The kubelet renames 0.log to 0.log.TIME when it is full, and later
		// compresses it, by way of a .tmp file. What the collector did not read
		// before that, while it was down or its queue was full, is still there.
		include: ["\(PodLogs)/*/*/*.log", "\(PodLogs)/*/*/*.log.*"]
		compression: "auto"
		exclude: [
			// Its own, since a fault in sending would be a line to send.
			"\(PodLogs)/\(NS)_*/*/*",
			"\(PodLogs)/*/*/*.tmp",
		]
		start_at:          "beginning"
		include_file_path: true
		include_file_name: false
		storage:           "file_storage"
		// When the store does not answer, stop reading, and lose nothing until
		// the kubelet drops the file.
		retry_on_failure: {
			enabled:          true
			max_elapsed_time: "0s"
		}
		resource: "k8s.node.name": "${env:NODE_NAME}"
		// The operator container does these three steps in one, but does not say
		// whether the last part of a line is there.
		operators: [
			{
				id:    "cri"
				type:  "regex_parser"
				regex: "^(?P<time>[^ ]+) (?P<stream>stdout|stderr) (?P<logtag>[FP])[^ ]*( (?P<text>.*))?$"
				timestamp: {
					parse_from:  "attributes.time"
					layout_type: "gotime"
					layout:      "2006-01-02T15:04:05.999999999Z07:00"
				}
			},
			{
				id:         "path"
				type:       "regex_parser"
				parse_from: "attributes[\"log.file.path\"]"
				parse_to:   "attributes.path"
				regex:      "^.*/(?P<namespace>[^_/]+)_(?P<pod>[^_/]+)_(?P<uid>[^/]+)/(?P<container>[^/]+)/[0-9]+[.]log([.][^/]+)?$"
				cache: size: 512
			},
			// The two streams of a container share its file. The files of one
			// container are read side by side, so the parts of a line are joined
			// within one file: a long line that is in two of them, or that is
			// being written when its file is renamed, stays in parts, and has no
			// project.
			{type: "add", field: "attributes.source", value: "EXPR(attributes[\"log.file.path\"] + \" \" + attributes.stream)"},
			{
				id:                 "parts"
				type:               "recombine"
				combine_field:      "attributes.text"
				combine_with:       ""
				is_last_entry:      "attributes.logtag == 'F'"
				source_identifier:  "attributes.source"
				overwrite_with:     "newest"
				max_batch_size:     0
				max_log_size:       "1MiB"
				force_flush_period: "10s"
			},
			{type: "move", from: "attributes.path.namespace", to: "resource[\"k8s.namespace.name\"]"},
			{type: "move", from: "attributes.path.pod", to: "resource[\"k8s.pod.name\"]"},
			{type: "move", from: "attributes.path.uid", to: "resource[\"k8s.pod.uid\"]"},
			{type: "move", from: "attributes.path.container", to: "resource[\"k8s.container.name\"]"},
			{type: "move", from: "attributes.stream", to: "attributes[\"log.iostream\"]"},
			{type: "move", from: "attributes.text", to: "body"},
			for F in ["attributes.path", "attributes.time", "attributes.source", "attributes[\"log.file.path\"]"] {type: "remove", field: F},
		]
	}

	processors: {
		memory_limiter: {
			check_interval:         "1s"
			limit_percentage:       75
			spike_limit_percentage: 15
		}
		// The label that a claim's namespace has, and the name of the app that a
		// pod is part of. Not otel_annotations, which would let a pod's
		// annotation set any field, holos.project too.
		k8s_attributes: {
			auth_type:                 "serviceAccount"
			wait_for_metadata:         true
			wait_for_metadata_timeout: "60s"
			filter: node_from_env_var: "NODE_NAME"
			extract: {
				metadata: ["service.name"]
				labels: [{from: "namespace", key: "holos.run/project", tag_name: "namespace.project"}]
				otel_annotations: false
			}
			pod_association: [
				{sources: [{from: "resource_attribute", name: "k8s.pod.uid"}]},
				// The files of a static pod have its manifest's hash for a UID.
				{sources: [{from: "resource_attribute", name: "k8s.pod.name"}, {from: "resource_attribute", name: "k8s.namespace.name"}]},
			]
		}
		"transform/identify": {
			error_mode: "silent"
			log_statements: [{context: "log", statements: Identify}]
		}
		// One worker's log has the records of many apps. The store keeps the
		// records with the same resource together.
		groupbyattrs: keys: ["holos.project", "service.name"]
		"transform/resource": {
			error_mode: "silent"
			log_statements: [{
				context: "resource"
				statements: [
					"set(resource.attributes[\"service.name\"], resource.attributes[\"k8s.container.name\"]) where resource.attributes[\"service.name\"] == nil",
					"delete_key(resource.attributes, \"namespace.project\")",
					"delete_key(resource.attributes, \"k8s.pod.uid\")",
				]
			}]
		}
	}

	exporters: "otlp_http/logs": {
		logs_endpoint: "https://\(L.store.host):\(L.store.port)/insert/opentelemetry/v1/logs"
		tls: ca_file: "\(CA)/\(PrivateCA.bundleKey)"
		timeout: "30s"
		retry_on_failure: {
			enabled:          true
			max_interval:     "30s"
			max_elapsed_time: "0s"
		}
		// What was read and not yet stored is on the node's disk, so that a
		// restart does not lose it. When the queue is full the reader waits, and
		// the rest stays in the files. A collector that is killed can send a
		// batch twice, and lose what it read in the last tenth of a second.
		sending_queue: {
			enabled:           true
			storage:           "file_storage"
			block_on_overflow: true
			num_consumers:     2
			sizer:             "bytes"
			queue_size:        67108864
			batch: {
				flush_timeout: "1s"
				min_size:      1048576
				max_size:      4194304
			}
		}
	}

	service: {
		extensions: ["health_check", "file_storage"]
		pipelines: logs: {
			receivers: ["file_log"]
			processors: ["memory_limiter", "k8s_attributes", "transform/identify", "groupbyattrs", "transform/resource"]
			exporters: ["otlp_http/logs"]
		}
		telemetry: {
			logs: encoding: "json"
			metrics: readers: [{pull: exporter: prometheus: {host: "0.0.0.0", port: C.metricsPort}}]
		}
	}
}

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.openTelemetryCollector != _|_ {(#ResourcesTasks & {
	resources: {
		// The node's directories, which only a privileged namespace admits.
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "privileged"

		ServiceAccount: (C.name): metadata: namespace: NS

		ClusterRole: (C.name): rules: [{
			apiGroups: [""]
			resources: ["pods", "namespaces"]
			verbs: ["get", "list", "watch"]
		}]
		ClusterRoleBinding: (C.name): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: C.name}
			subjects: [{kind: "ServiceAccount", name: C.name, namespace: NS}]
		}

		ConfigMap: (C.name): {
			metadata: namespace: NS
			data: "config.yaml": yaml.Marshal(Config)
		}

		DaemonSet: (C.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: C.labels
				updateStrategy: rollingUpdate: maxUnavailable: "34%"
				template: {
					metadata: {
						labels: C.labels
						annotations: "holos.run/config-sha256": hex.Encode(sha256.Sum256(yaml.Marshal(Config)))
					}
					spec: {
						serviceAccountName: C.name
						// Every node, whatever its taint: the microVMs', the
						// Holos API's and the control plane's too.
						tolerations: [{operator: "Exists"}]
						terminationGracePeriodSeconds: 30
						// The logs are root's alone.
						securityContext: {
							runAsUser:  0
							runAsGroup: 0
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							let Pin = Cluster.pins.openTelemetryCollector
							name:  C.name
							image: "ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector-contrib:\(Pin.version)@\(Pin.digest)"
							args: ["--config=\(Conf)/config.yaml"]
							env: [
								{name: "NODE_NAME", valueFrom: fieldRef: fieldPath: "spec.nodeName"},
								{name: "GOMEMLIMIT", value: "320MiB"},
							]
							ports: [
								{name: "metrics", containerPort: C.metricsPort},
								{name: "health", containerPort: C.healthPort},
							]
							readinessProbe: httpGet: {path: "/", port: "health"}
							resources: {
								requests: {cpu: "25m", memory: "128Mi"}
								// The first read of a node's files is long, and
								// has to leave the node its CPU.
								limits: {cpu: "500m", memory: "448Mi"}
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "config", mountPath: Conf, readOnly: true},
								{name: "private-ca", mountPath: CA, readOnly: true},
								{name: "pod-logs", mountPath: PodLogs, readOnly: true},
								{name: "state", mountPath: State},
							]
						}]
						volumes: [
							{name: "config", configMap: name: C.name},
							{name: "private-ca", configMap: name: PrivateCA.bundle},
							{name: "pod-logs", hostPath: {path: PodLogs, type: "Directory"}},
							{name: "state", hostPath: {path: State, type: "DirectoryOrCreate"}},
						]
					}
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

		if Monitoring.enabled {
			NetworkPolicy: "allow-prometheus": {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: C.labels
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
							podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
						}]
						ports: [{protocol: "TCP", port: "metrics"}]
					}]
				}
			}
			PodMonitor: (C.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: C.labels
					podMetricsEndpoints: [{port: "metrics", interval: "30s"}]
				}
			}
			PrometheusRule: (C.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: C.name
					rules: [{
						// The store refused a batch for good, so it is gone.
						alert: "LogsRefused"
						// The counter is not there until the first one, which an
						// increase does not see.
						expr: "increase(otelcol_exporter_send_failed_log_records{namespace=\"\(NS)\"}[15m]) > 0 or (otelcol_exporter_send_failed_log_records{namespace=\"\(NS)\"} > 0 unless otelcol_exporter_send_failed_log_records{namespace=\"\(NS)\"} offset 15m)"
						labels: severity: "warning"
						annotations: {
							summary:     "The store of the logs refused records."
							description: "The collector {{ $labels.pod }} could not store {{ $value | humanize }} records in the last 15 minutes, and dropped them. Its log says why."
						}
					}, {
						alert: "LogsNotSent"
						// A busy node always has a batch on its way, so it is also
						// one whose collector stored nothing.
						expr: "min_over_time(otelcol_exporter_queue_size{namespace=\"\(NS)\"}[15m]) > 0 unless on (pod) increase(otelcol_exporter_sent_log_records{namespace=\"\(NS)\"}[15m]) > 0"
						for:  "5m"
						labels: severity: "warning"
						annotations: {
							summary:     "The logs of a node wait to be stored."
							description: "The collector {{ $labels.pod }} has had logs to send for 20 minutes. The kubelet keeps the last 50 MB of a container's log, and what is older is lost."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
