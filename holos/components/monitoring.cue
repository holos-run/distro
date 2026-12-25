package holos

import (
	"list"
	"strconv"
	"strings"
)

// Monitoring is the platform's monitoring on a cluster that names
// kube-prometheus-stack (the See_What_Runs planning project): the names that the
// prometheus-operator-crds and kube-prometheus-stack components share with each
// component that Prometheus scrapes. What the cluster keeps, and where its alerts
// go, is #Cluster.monitoring (clusters.cue).
//
// Prometheus reads a ServiceMonitor, a PodMonitor or a PrometheusRule in a
// namespace of the platform's (namespaces) and in no other, so nothing that a
// project's people write changes what is scraped or which alert fires. A
// component renders its own monitor beside what the monitor selects, under
//
//	if Monitoring.enabled {
//
// so a cluster without the stack, which has no such kind, renders none.
//
// To bump a cluster, set its pins.kubePrometheusStack to the chart's version, the
// prometheus-operator-crds chart's of the same operator release (the appVersion
// of both), and the version and index digest of each image that the chart names;
// re-read the chart's values.yaml against the component's values; and re-render:
// holos pulls both charts by version into the components' vendor/ caches, which
// are committed.
Monitoring: {
	enabled: Takes["kube-prometheus-stack"]

	// namespace holds the operator, Prometheus, Alertmanager and
	// kube-state-metrics. It is outside the mesh, as most of the webhooks'
	// namespaces are, and Prometheus reaches a meshed pod's metrics in plain
	// text, which ztunnel lets through where no policy says otherwise.
	namespace: "monitoring"

	// name is the Prometheus's and the Alertmanager's, and what the chart
	// names the rest after.
	name: "platform"

	// caFile is the private CA's root in Prometheus's pod.
	caFile: "/etc/prometheus/configmaps/\(PrivateCA.bundle)/\(PrivateCA.bundleKey)"

	// operator is the Prometheus Operator, which serves its own webhook.
	operator: {
		name:        "prometheus-operator"
		certificate: "prometheus-operator-webhook"
		secret:      "prometheus-operator-webhook-tls"
	}

	// nodeExporter reads each node's own counters. Its pods use the node's
	// network, processes and root filesystem, which only a privileged
	// namespace admits, so it has a namespace of its own.
	nodeExporter: {
		name:      "node-exporter"
		namespace: "node-exporter"
	}

	// The versions, from the cluster's pin, which only a cluster that names
	// the components sets (clusters.cue): elsewhere they are left open, and
	// the components render nothing.
	charts: {
		stack: {
			name:     "oci://ghcr.io/prometheus-community/charts/kube-prometheus-stack"
			version?: string
			release:  "kube-prometheus-stack"
		}
		crds: {
			name:     "oci://ghcr.io/prometheus-community/charts/prometheus-operator-crds"
			version?: string
			release:  "prometheus-operator-crds"
		}
	}
	images: [string]: {tag: string, sha: string}
	let P = Cluster.pins.kubePrometheusStack
	if P != _|_ {
		charts: stack: version: P.version
		charts: crds: version:  P.crds.version
		images: {
			for NAME, I in P.images {
				(NAME): {
					tag: I.version
					sha: strings.TrimPrefix(I.digest, "sha256:")
				}
			}
		}
	}

	// retentionSize is where Prometheus drops its oldest metrics whatever
	// their age: 85% of its volume, which leaves room for the write-ahead log
	// and for a compaction. Prometheus counts its GB in powers of 1024.
	let Volume = strconv.Atoi(strings.TrimSuffix(Cluster.monitoring.metrics.volumeSize, "Gi"))
	retentionSize: "\(div(Volume*85, 100))GB"

	// databases are the namespaces of the platform's own CloudNativePG
	// clusters, whose instances the cloudnative-pg component's PodMonitor
	// selects. A project's database is in its project's namespace.
	databases: [
		Keycloak.namespace,
		if Quay.enabled {Quay.namespace},
		if Clair.enabled {Clair.namespace},
		if Takes.substrate {Substrate.namespace},
		for _, T in Temporals if T.taken {T.namespace},
		if Takes.coder {Coder.namespace},
	]

	// namespaces are the platform's: Kubernetes' own, and each one that a
	// component on the cluster makes, but for a claim's. Prometheus reads the
	// monitors and rules in these alone, and the default rules alert on the
	// workloads in these alone. A component that adds a namespace adds it here:
	// TestMonitoringNamespaces (holos/rendertest) checks the list against the
	// committed render.
	namespaces: list.SortStrings([
		"default",
		"kube-system",
		"cilium-secrets",
		"cert-manager",
		"cnpg-system",
		"external-secrets",
		"hello",
		"local-path-storage",
		"start",
		namespace,
		nodeExporter.namespace,
		ArgoCD.namespace,
		Istio.namespace,
		IngressGateway.namespace,
		"rustfs",
		Keycloak.namespace,
		PlatformController.namespace,
		PlatformAuthenticator.namespace,
		SecretsManager.namespace,
		SecretsManager.platform.orgNamespace,
		SecretsManager.platform.namespace,
		Headlamp.namespace,
		if Cluster.variant.storage == "ceph" {"ceph-csi-rbd"},
		if Quay.enabled {Quay.namespace},
		if Clair.enabled {Clair.namespace},
		if Takes.substrate for NS in [Substrate.namespace, Substrate.workerPool.namespace, "podcertificate-controller-system"] {NS},
		if Takes["substrate-shim"] {AteGateway.namespace},
		if Takes.kagent {Kagent.namespace},
		if Takes["toolhive-operator"] for NS in [ToolHive.operator.namespace, ToolHive.server.namespace] {NS},
		if Takes.kro {"kro"},
		if Takes.kyverno {"kyverno"},
		if Takes.kargo for NS in [Kargo.namespace, Kargo.systemNamespace, Kargo.sharedNamespace] {NS},
		if Promotion.enabled {Promotion.kargo.project},
		for _, T in Temporals if T.taken {T.namespace},
		if Takes["temporal-worker-controller"] {TemporalWorkerController.namespace},
		if Takes["temporal-worker-controller"] if Temporal.system {Temporal.previews.name},
		if Takes["render-worker"] {RenderWorker.namespace},
		if Takes.agentgateway {"agentgateway"},
		if Takes["holos-api"] {HolosAPI.namespace},
		if Takes.capabilities {Capabilities.controller.namespace},
		if Capabilities.repositories.enabled {Capabilities.repositories.namespace},
		if Capabilities.projects.enabled {Capabilities.projects.namespace},
		if Capabilities.temporal.enabled {Capabilities.temporal.namespace},
		if Capabilities.temporal.enabled {Capabilities.temporal.workers.namespace},
		if Takes["holos-broker"] {HolosBroker.namespace},
		if Takes.coder for NS in [Coder.namespace, Coder.agentNamespace] {NS},
		if logs.enabled for NS in [logs.store.namespace, logs.collector.namespace] {NS},
		if Takes["telemetry-reader"] {TelemetryReader.namespace},
		if Takes["caller-lookup"] {CallerLookup.namespace},
	])

	// selector selects those namespaces by name, and pattern is a PromQL regular
	// expression that matches them.
	selector: matchExpressions: [{
		key:      "kubernetes.io/metadata.name"
		operator: "In"
		values:   namespaces
	}]
	pattern: strings.Join(namespaces, "|")

	// logs is how the cluster keeps its logs, on one that names victoria-logs and
	// opentelemetry-collector: the collector reads the log of every pod on its
	// node, writes on each record the project it belongs to, and sends it to the
	// store. A record's project is never taken from what a project wrote
	// (components/opentelemetry-collector).
	logs: {
		enabled: Takes["victoria-logs"]

		// store is VictoriaLogs. Its namespace is for the stores of the projects'
		// logs, and is not the platform's Prometheus's, whose policies admit every
		// pod beside it.
		store: {
			name:        "victoria-logs"
			namespace:   "telemetry"
			certificate: "victoria-logs"
			secret:      "victoria-logs-tls"
			port:        9428
			host:        "\(name).\(namespace).svc"
			labels: "app.kubernetes.io/name": name

			// maxDiskUsagePercent is where it drops its oldest days whatever
			// their age.
			maxDiskUsagePercent: 80
		}

		// collector is the OpenTelemetry Collector, a DaemonSet, in a namespace of
		// its own, since only a privileged one admits a pod that mounts the
		// node's logs.
		collector: {
			name:      "opentelemetry-collector"
			namespace: "opentelemetry-collector"
			labels: "app.kubernetes.io/name": name
			metricsPort: 8888
			healthPort:  13133
		}

		// substrateNamespaces are where Agent Substrate runs. A record there may
		// name the project and the actor it is about, which Substrate writes and
		// an actor cannot. In no other namespace does a record's text say whose
		// it is, but for sharedServices.
		substrateNamespaces: [if Takes.substrate for NS in [Substrate.workerPool.namespace, Substrate.namespace] {NS}]

		// sharedServices are the namespaces of the platform's services that work
		// for many projects and prove each caller. What they write in a JSON line
		// about the caller is believed: holos.project, its project;
		// client.service.name, its app, by the name that the app's own records
		// have, but for a name that is cut there (cutName); and ate.actor.name, its actor on Substrate.
		sharedServices: [if Takes.agentgateway {"agentgateway"}]

		// gateway is the ingress Gateway's namespace, whose log of refusals
		// (RequestLog, components/istio.cue) has the host that was called. A host
		// in a project's own zone, any name under <project>.<zone>, gives the
		// record that project: zones are the static sites' and the workloads'
		// URLs', and domain is the zone of the claims in Git. Only the platform
		// gives out these names. notProjects are the labels under domain that are
		// a zone of the platform and no project. A host outside all of them, such
		// as a platform service's or a stack's, leaves the record to the platform.
		gateway: {
			namespace: IngressGateway.namespace
			zones: ["sites.\(IngressGateway.domain)", Capabilities.urls.zone.domain]
			domain: IngressGateway.domain
			notProjects: ["sites", Capabilities.urls.zone.label, "ate", "stacks", "app"]
		}

		// cutName matches the actor's name of a Workload whose own name was too
		// long. capabilities-controller names the actor of the Workload web
		// workload-web, and cuts a long name and ends it in a hash
		// (holos-run/capabilities, internal/workload, ActorName). In a record a
		// Workload has its actor's name without workload-, but a cut one stays
		// whole. The collector names it so. The model gateway does too, on a cluster
		// without caller-lookup, and otherwise gives the whole name (CallerLookup).
		cutName: "^workload-.{30,}-[0-9a-f]{10}$"
	}

	// gateway is the door by which the projects' apps and agents send their own
	// metrics and traces, on a cluster that names opentelemetry-gateway: the
	// OpenTelemetry Collector once more, as a Deployment that no log passes
	// through (components/opentelemetry-gateway). A sender needs a token that
	// Kubernetes or Agent Substrate signed for host, and the project comes from it.
	gateway: {
		enabled: Takes["opentelemetry-gateway"]

		name:      "opentelemetry-gateway"
		namespace: logs.collector.namespace
		labels: "app.kubernetes.io/name": name

		// host is the name that a sender reaches it at, and the audience of the
		// token.
		host: "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"

		// ports are OTLP's, over gRPC and over HTTP, and those of its health, of
		// its own metrics and of the records it counts for each project.
		ports: {
			grpc:    4317
			http:    4318
			health:  13133
			metrics: 8888
			counts:  8889
		}

		// agentName is service.name on what a kagent agent sends.
		agentName: "unknown_agent"
	}

	// receiver is where the platform's alerts go (#Cluster.monitoring.alerts),
	// slack or email, or none.
	receiver: {
		let A = Cluster.monitoring.alerts
		kind: *"none" | "slack" | "email"
		settings: *null | {secret: string, key: string, ...}
		for KIND, R in [if A.receiver != _|_ {A.receiver}, {}][0] {
			kind:     KIND
			settings: R
		}

		// file is the key in Alertmanager's pod, where the operator mounts the
		// Secrets that the Alertmanager names.
		if settings != null {
			file: "/etc/alertmanager/secrets/\(settings.secret)/\(settings.key)"
		}
	}
}
