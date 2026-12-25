package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// opentelemetry-gateway is the door by which a project's apps and agents send
// their metrics and traces (Monitoring.gateway, components/monitoring.cue). It
// takes OpenTelemetry's protocol, OTLP, and wants a token on each request that
// Kubernetes or Agent Substrate signed for this door alone. Nobody can send as
// another project:
//
//  1. The extension oidc checks the token: its signature, by the keys that
//     telemetry-reader keeps (TelemetryReader.keys), so that this starts and works
//     while an issuer is down, its audience and its time. Without a good one the
//     answer is 401.
//  2. transform/claim deletes each field that says whose a record is, or that this
//     configuration reads (Own), in every spelling that ends as the same label in
//     Prometheus, wherever the sender put it. Then it writes what the token says.
//  3. k8s_attributes looks the namespace and the pod up. The namespace is a project
//     when its label holos.run/project is its own name, as for the logs.
//  4. transform/project writes holos.project and service.name, on the resource and
//     on each data point, since Prometheus prefers a data point's label.
//  5. filter/proven drops what has no project. The sender gets 200, since an error
//     would make it send the same again.
//
// The token is known only until a batch is made, so nothing before the exporters may
// batch. Nor may anything after it: a store that refuses one sample of a request
// can leave out the rest, so no request holds the records of two projects.
//
// It is a Deployment of its own, and not a port of opentelemetry-collector's
// DaemonSet. That one runs as root and has every project's log on its node, and
// what it does for the logs must not stop when a project sends too much here. It is
// also a component of its own, since the keys come from telemetry-reader, which
// syncs after opentelemetry-collector.
//
// The metrics go to the Prometheus of the projects (Monitoring.projects), which
// lets this program alone write, on a cluster that has it. No store keeps traces of
// projects yet. The records of both are counted for each project too, for the
// platform's Prometheus.
//
// Prometheus' label job is <project>/<app>, made of what this wrote on the resource,
// and takes the place of a label job that the app put on a data point. A metric
// whose values are differences and not sums (delta) is not kept.
let G = Monitoring.gateway
let NS = G.namespace
let Conf = "/etc/opentelemetry-gateway"
let Keys = "/etc/token-keys"
let K = TelemetryReader.keys.files
let CA = "/etc/private-ca"
let P = Monitoring.projects

// Labels are the most labels that an app may put on a data point, and Long the most
// bytes in the value of one. What is over is cut, since each is kept with the series.
let Labels = 30
let Long = 1024

// The two issuers of tokens.
let Kubernetes = Cluster.serviceAccountIssuer
let Actors = Substrate.issuer

let Label = "[a-z0-9]([-a-z0-9]*[a-z0-9])?"
let Token = "otelcol.client.auth.attributes"
let Subject = "\(Token)[\"subject\"]"
let ByActor = "\(Token)[\"claims.iss\"] == \(json.Marshal(Actors)) and IsMatch(\(Subject), \"^actor/\(Label)/\(Label)$$\")"
let ByPod = "\(Token)[\"claims.iss\"] == \(json.Marshal(Kubernetes)) and IsMatch(\(Subject), \"^system:serviceaccount:\(Label):[^:/]+$$\")"
let Pod = "\(Token)[\"claims.kubernetes.io\"][\"pod\"]"

// Spelled is a pattern of each key that Prometheus would write as the words of one
// of IN with _ between them, which it writes for each character that is not a letter
// or a digit of ASCII. It names both cases of each letter: with (?i) the long s and
// the Kelvin sign would count as letters here, and one of them between two words
// would hide the key.
let Spelled = {
	IN: [...string]
	let Any = "[^a-zA-Z0-9]"
	let Keys = [for I in IN {
		strings.Join([for W in strings.Split(I, ".") {
			strings.Join([for C in strings.Split(W, "") {"[\(C)\(strings.ToUpper(C))]"}], "")
		}], "\(Any)+")
	}]
	out: "^\(Any)*(\(strings.Join(Keys, "|")))\(Any)*$$"
}

// Own are the fields that a sender does not write. holos can hold {project: X},
// which a store may write as holos.project. Those of the pod and the namespace are
// what k8s_attributes looks up. service.namespace is the project once more, since
// Prometheus' label job is made of it.
let Own = ["holos", "holos.project", "service.name", "service.namespace", "client.service.name"]
let Looked = ["k8s.namespace.name", "k8s.pod.name", "k8s.pod.uid", "namespace.project"]

// Never are fields that no metric has, since each value would be a new series.
let Never = ["user.id", "trace.id", "span.id"]

// Holders are keys that hold one of the fields when their value is a map, and are a
// sender's own label when it is not. flatten would make one key of the two, but it
// repeats the outer key for each inner one, so that a small request fills the memory.
let Holders = ["service", "client", "client.service", "user"]

let Delete = {
	AT: string
	FIELDS: [...string]
	KEY: *"attributes" | string
	out: ["delete_matching_keys(\(AT).\(KEY), \(json.Marshal((Spelled & {IN: FIELDS}).out)))", for H in Holders {
		"delete_matching_keys(\(AT).\(KEY), \"^\(strings.Replace(H, ".", "[.]", -1))$$\") where IsMap(\(AT).\(KEY)[\"\(H)\"])"
	}]
}

// A person is Keycloak's ID and never an email, so a span keeps a user.id of that
// form alone.
let Person = "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$$"

let ClaimResource = {
	context: "resource"
	statements: [
		for S in (Delete & {AT: "resource", FIELDS: list.Concat([Own, Looked, Never])}).out {S},
		"set(resource.attributes[\"k8s.namespace.name\"], ExtractPatterns(\(Subject), \"^actor/(?P<p>[^/]+)/\")[\"p\"]) where \(ByActor)",
		"set(resource.attributes[\"service.name\"], ExtractPatterns(\(Subject), \"^actor/[^/]+/(?P<a>[^/]+)$$\")[\"a\"]) where \(ByActor)",
		"set(resource.attributes[\"k8s.namespace.name\"], ExtractPatterns(\(Subject), \"^system:serviceaccount:(?P<p>[^:]+):\")[\"p\"]) where \(ByPod)",
		"set(resource.attributes[\"k8s.pod.name\"], \(Pod)[\"name\"]) where \(ByPod) and \(Pod) != nil",
		"set(resource.attributes[\"k8s.pod.uid\"], \(Pod)[\"uid\"]) where \(ByPod) and \(Pod) != nil",
	]
}
let ClaimScope = {
	context: "scope"
	statements: (Delete & {AT: "scope", FIELDS: list.Concat([Own, Never])}).out
}

// Name is the app's name, as the logs have it (Monitoring.logs.cutName). A session
// of a kagent agent has a name of its own, which says nothing of the agent, and a
// new one each time, so all of them have one name until the agent behind a token
// can be asked for.
let App = "resource.attributes[\"service.name\"]"
let Name = [
	"set(\(App), \(json.Marshal(G.agentName))) where \(ByActor) and IsMatch(\(App), \"^session-\")",
	"replace_pattern(\(App), \"^workload-\", \"\") where \(ByActor) and not IsMatch(\(App), \"\(strings.Replace(Monitoring.logs.cutName, "$", "$$", -1))\")",
	// k8s_attributes finds no name for a token that is no pod's, and none for a pod
	// that it has not heard of yet.
	"set(\(App), ExtractPatterns(\(Subject), \":(?P<a>[^:]+)$$\")[\"a\"]) where \(ByPod) and \(App) == nil",
]
let ProjectResource = {
	context: "resource"
	statements: [
		"set(resource.attributes[\"holos.project\"], resource.attributes[\"k8s.namespace.name\"]) where resource.attributes[\"k8s.namespace.name\"] != nil and resource.attributes[\"namespace.project\"] == resource.attributes[\"k8s.namespace.name\"]",
		"set(resource.attributes[\"service.namespace\"], resource.attributes[\"holos.project\"]) where resource.attributes[\"holos.project\"] != nil",
		for S in Name {S},
		"delete_key(resource.attributes, \"namespace.project\")",
		"delete_key(resource.attributes, \"k8s.pod.uid\")",
		// An actor is in no namespace of its project's.
		"delete_key(resource.attributes, \"k8s.namespace.name\") where \(ByActor)",
	]
}

let Config = {
	extensions: {
		health_check: endpoint: "0.0.0.0:\(G.ports.health)"
		oidc: {
			attribute: "authorization"
			providers: [
				{issuer_url: Kubernetes, audience: G.host, public_keys_file: "\(Keys)/\(K.kubernetes)"},
				if Takes.substrate {issuer_url: Actors, audience: G.host, public_keys_file: "\(Keys)/\(K.actors)"},
			]
		}
	}

	receivers: otlp: protocols: {
		let Auth = {authenticator: "oidc"}
		grpc: {
			endpoint:              "0.0.0.0:\(G.ports.grpc)"
			auth:                  Auth
			max_recv_msg_size_mib: 4
		}
		http: {
			endpoint: "0.0.0.0:\(G.ports.http)"
			auth:     Auth
			// After it is unpacked too.
			max_request_body_size: 4194304
		}
	}

	processors: {
		// Above it the answer is one that a sender tries again.
		memory_limiter: {
			check_interval:         "1s"
			limit_percentage:       75
			spike_limit_percentage: 15
		}
		"transform/claim": {
			error_mode: "propagate"
			trace_statements: [ClaimResource, ClaimScope, for C in ["span", "spanevent"] {
				context: C
				statements: [
					// A key can be there twice, so what is kept is written again.
					"set(\(C).cache[\"person\"], \(C).attributes[\"user.id\"]) where IsString(\(C).attributes[\"user.id\"]) and IsMatch(\(C).attributes[\"user.id\"], \"\(Person)\")",
					for S in (Delete & {AT: C, FIELDS: list.Concat([Own, ["user.id"]])}).out {S},
					"set(\(C).attributes[\"user.id\"], \(C).cache[\"person\"]) where \(C).cache[\"person\"] != nil",
				]
			}]
			metric_statements: [ClaimResource, ClaimScope, {
				context: "datapoint"
				statements: [
					for S in (Delete & {AT: "datapoint", FIELDS: list.Concat([Own, Never])}).out {S},
					"limit(datapoint.attributes, \(Labels), [])",
					"truncate_all(datapoint.attributes, \(Long))",
				]
			}, {
				context: "exemplar"
				statements: (Delete & {AT: "exemplar", KEY: "filtered_attributes", FIELDS: list.Concat([Own, ["user.id"]])}).out
			}]
		}
		// As the logs' (components/opentelemetry-collector), but for the pods of
		// every node, and a pod is known by its token alone, never by its address.
		k8s_attributes: {
			auth_type:                 "serviceAccount"
			wait_for_metadata:         true
			wait_for_metadata_timeout: "60s"
			extract: {
				metadata: ["service.name"]
				labels: [{from: "namespace", key: "holos.run/project", tag_name: "namespace.project"}]
				otel_annotations: false
			}
			pod_association: [{sources: [{from: "resource_attribute", name: "k8s.pod.uid"}]}]
		}
		"transform/project": {
			error_mode: "propagate"
			trace_statements: [ProjectResource]
			metric_statements: [ProjectResource, {
				context: "datapoint"
				statements: [for F in ["holos.project", "service.name"] {
					"set(datapoint.attributes[\"\(F)\"], resource.attributes[\"\(F)\"]) where resource.attributes[\"\(F)\"] != nil"
				}]
			}]
		}
		"filter/proven": {
			error_mode: "propagate"
			let Unproven = ["resource.attributes[\"holos.project\"] == nil"]
			traces: span: Unproven
			metrics: datapoint: list.Concat([Unproven, [for S in Cluster.monitoring.projects.stopped {"resource.attributes[\"holos.project\"] == \(json.Marshal(S))"}]])
		}
		// The rest of a sender's resource would be labels of the counts, such as
		// instance, and each new value a series of the platform's Prometheus.
		"transform/counts": {
			error_mode: "propagate"
			metric_statements: [{
				context: "resource"
				statements: ["keep_keys(resource.attributes, [])"]
			}, {
				// count takes the time from the records, whose order is not that
				// of the requests. The batch before this makes one line of them,
				// since a count with an older time than the last is lost.
				context: "datapoint"
				statements: ["set(datapoint.start_time, Now())", "set(datapoint.time, Now())"]
			}]
		}
		batch: timeout: "1s"
		// count gives the number of each request, and a counter is their sum.
		delta_to_cumulative: max_stale: "1h"
	}

	connectors: count: {
		let By = [{key: "holos.project"}]
		spans: "telemetry.received.spans": {
			description: "Spans that a project's apps and agents sent."
			attributes:  By
		}
		datapoints: "telemetry.received.datapoints": {
			description: "Data points of metrics that a project's apps and agents sent."
			attributes:  By
		}
	}

	exporters: {
		prometheus: {
			endpoint:          "0.0.0.0:\(G.ports.counts)"
			metric_expiration: "1h"
		}
		if P.enabled {
			prometheus_remote_write: {
				http: {
					endpoint: "https://\(P.host):\(P.port)/api/v1/write"
					tls: ca_file: "\(CA)/\(PrivateCA.bundleKey)"
				}
				// Requests that wait in memory while the store does not answer.
				remote_write_queue: queue_size: 1000
				// It would be one more series for each app and each start of it,
				// with whatever the sender said of itself.
				target_info: enabled: false
			}
		}
	}

	service: {
		extensions: ["health_check", "oidc"]
		pipelines: {
			let Proven = {
				receivers: ["otlp"]
				processors: ["memory_limiter", "transform/claim", "k8s_attributes", "transform/project", "filter/proven"]
				exporters: ["count"]
			}
			traces: Proven
			metrics: {
				receivers:  Proven.receivers
				processors: Proven.processors
				exporters: list.Concat([Proven.exporters, [if P.enabled {"prometheus_remote_write"}]])
			}
			"metrics/counts": {
				receivers: ["count"]
				processors: ["batch", "transform/counts", "delta_to_cumulative"]
				exporters: ["prometheus"]
			}
		}
		telemetry: {
			logs: encoding: "json"
			metrics: readers: [{pull: exporter: prometheus: {host: "0.0.0.0", port: G.ports.metrics}}]
		}
	}
}

// A cluster that names the component sets its pin (clusters.cue).
holos: spec: tasks: {if Cluster.pins.openTelemetryCollector != _|_ {(#ResourcesTasks & {
	resources: {
		// The namespace is opentelemetry-collector's, and so are its policy that
		// denies ingress and the keys.
		ServiceAccount: (G.name): metadata: namespace: NS

		// The names and labels of pods and namespaces, and the owners by which a
		// pod's app has its name.
		ClusterRole: (G.name): rules: [{
			apiGroups: [""]
			resources: ["pods", "namespaces"]
			verbs: ["get", "list", "watch"]
		}]
		ClusterRoleBinding: (G.name): {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: G.name}
			subjects: [{kind: "ServiceAccount", name: G.name, namespace: NS}]
		}

		ConfigMap: (G.name): {
			metadata: namespace: NS
			data: "config.yaml": yaml.Marshal(Config)
		}

		Deployment: (G.name): {
			metadata: {
				namespace: NS
				labels:    G.labels
			}
			spec: {
				replicas: 2
				selector: matchLabels: G.labels
				template: {
					metadata: {
						// In the mesh, its pods alone, so that no token crosses the
						// network in plain text.
						labels: G.labels & Istio.ambient
						annotations: "holos.run/config-sha256": hex.Encode(sha256.Sum256(yaml.Marshal(Config)))
					}
					spec: {
						serviceAccountName: G.name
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
							labelSelector: matchLabels: G.labels
						}]
						containers: [{
							let Pin = Cluster.pins.openTelemetryCollector
							name:  G.name
							image: "ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector-contrib:\(Pin.version)@\(Pin.digest)"
							args: ["--config=\(Conf)/config.yaml"]
							env: [{name: "GOMEMLIMIT", value: "400MiB"}]
							ports: [for N, PORT in G.ports {name: N, containerPort: PORT}]
							readinessProbe: httpGet: {path: "/", port: "health"}
							resources: {
								requests: {cpu: "50m", memory: "128Mi"}
								limits: {cpu: "1", memory: "512Mi"}
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							volumeMounts: [
								{name: "config", mountPath: Conf, readOnly: true},
								// A directory, so that the kubelet changes the files in
								// place, and the collector reads them again.
								{name: "keys", mountPath: Keys, readOnly: true},
								if P.enabled {name: "private-ca", mountPath: CA, readOnly: true},
							]
						}]
						volumes: [
							{name: "config", configMap: name: G.name},
							// The pod waits until telemetry-reader has written each file.
							{name: "keys", configMap: {
								name: TelemetryReader.keys.name
								items: [
									{key: K.kubernetes, path: K.kubernetes},
									if Takes.substrate {key: K.actors, path: K.actors},
								]
							}},
							if P.enabled {name: "private-ca", configMap: {
								name: PrivateCA.bundle
								items: [{key: PrivateCA.bundleKey, path: PrivateCA.bundleKey}]
							}},
						]
					}
				}
			}
		}

		Service: (G.name): {
			metadata: {
				namespace: NS
				labels:    G.labels
			}
			spec: {
				selector: G.labels
				ports: [
					{name: "grpc", port: G.ports.grpc, targetPort: "grpc", appProtocol: "kubernetes.io/h2c"},
					{name: "http", port: G.ports.http, targetPort: "http"},
				]
			}
		}

		// Any pod in the mesh may reach the two ports, since a project that is
		// claimed in the console is in no list here. The token says which project it
		// is. A caller outside the mesh would send its token in plain text, and is
		// refused. The other ports have the numbers of every project, and a caller
		// in the mesh has no use for them: only one without an identity gets there,
		// and the NetworkPolicy says which.
		AuthorizationPolicy: (G.name): {
			metadata: namespace: NS
			spec: {
				selector: matchLabels: G.labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: ["*"]}]
					to: [{operation: ports: ["\(G.ports.grpc)", "\(G.ports.http)"]}]
				}, if Monitoring.enabled {
					from: [{source: notPrincipals: ["*"]}]
					to: [{operation: ports: ["\(G.ports.metrics)", "\(G.ports.counts)"]}]
				}]
			}
		}
		NetworkPolicy: (G.name): {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: G.labels
				policyTypes: ["Ingress"]
				ingress: [{
					// The mesh, HBONE. ztunnel then holds the caller to the policy above.
					ports: [{protocol: "TCP", port: 15008}]
				}, if Monitoring.enabled {
					from: [{
						namespaceSelector: matchLabels: "kubernetes.io/metadata.name": Monitoring.namespace
						podSelector: matchLabels: "app.kubernetes.io/name":            "prometheus"
					}]
					ports: [{protocol: "TCP", port: "metrics"}, {protocol: "TCP", port: "counts"}]
				}]
			}
		}

		if Monitoring.enabled {
			PodMonitor: (G.name): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: G.labels
					podMetricsEndpoints: [{port: "metrics", interval: "30s"}, {port: "counts", interval: "30s"}]
				}
			}
			PrometheusRule: (G.name): {
				metadata: namespace: NS
				spec: groups: [{
					name: G.name
					rules: [{
						alert: "TelemetryRefused"
						expr: strings.Join([for R in ["spans", "metric_points"] {
							"(sum(increase({__name__=~\"otelcol_receiver_refused_\(R)(_total)?\",namespace=\"\(NS)\",pod=~\"\(G.name)-.*\"}[15m])) or vector(0))"
						}], " + ") + " > 0"
						for: "15m"
						labels: severity: "warning"
						annotations: {
							summary:     "The door for projects' metrics and traces refuses records that it should take."
							description: "In the last 15 minutes it answered {{ $value | humanize }} spans and data points with an error, although their token was good. It is short of memory, or a rule fails. Its log says why."
						}
					}]
				}]
			}
		}
	}
}).tasks
}}
