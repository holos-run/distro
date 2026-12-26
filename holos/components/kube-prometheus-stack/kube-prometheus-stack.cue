package holos

import (
	"encoding/json"
	"list"
)

// kube-prometheus-stack is the platform's monitoring (Monitoring,
// components/monitoring.cue), from the prometheus-community chart of the name:
// the Prometheus Operator, one Prometheus, one Alertmanager, node-exporter on
// every node, kube-state-metrics, and the chart's default rules. Grafana is left
// out: its licence, the AGPL, is one that many platform teams may not run, and
// the platform's dashboards are another component's (docs/foundation/monitoring.md).
//
// Prometheus and Alertmanager have no sign-in of their own, so neither has a
// route, and the namespace's NetworkPolicies admit no pod of another
// namespace but the Prometheus of the projects (Monitoring.projects), which copies
// what this one measures of them. A platform engineer reaches one with kubectl
// port-forward (README.md, Monitoring).
//
// The operator runs that Prometheus too, whose namespace is here, since the
// operator does not start without its rights there.
//
// A default rule is on only where it can be evaluated. Talos binds the
// scheduler and the controller manager to the node's loopback and serves etcd's
// metrics nowhere, and Cilium takes kube-proxy's place, so none of the four can
// be scraped, and each one's scrape and rules are off. Otherwise each would
// report its part as down from the first day.
let M = Monitoring
let NS = M.namespace
let S = Cluster.monitoring

// Restricted is the restricted Pod Security standard for a container.
let Restricted = {
	allowPrivilegeEscalation: false
	readOnlyRootFilesystem:   true
	capabilities: drop: ["ALL"]
}

// Labels are what the chart puts on each part's pods, for the NetworkPolicies.
let OperatorLabels = {
	app:     "kube-prometheus-stack-operator"
	release: M.charts.stack.release
}

// AlertmanagerConfig is Alertmanager's configuration. An alert goes to the
// platform's receiver (Monitoring.receiver) or, where the cluster names none, to
// the receiver none, which sends nothing. Two alerts of the default rules never
// go anywhere: Watchdog, which always fires, for an outside service that is told
// when it stops, and InfoInhibitor, which only mutes. An alert of severity info
// is for a person who looks, so it is listed and not sent.
let AlertmanagerConfig = {
	global: resolve_timeout: "5m"
	inhibit_rules: [
		{
			source_matchers: ["severity = critical"]
			target_matchers: ["severity =~ warning|info"]
			equal: ["namespace", "alertname"]
		},
		{
			source_matchers: ["severity = warning"]
			target_matchers: ["severity = info"]
			equal: ["namespace", "alertname"]
		},
		{
			source_matchers: ["alertname = InfoInhibitor"]
			target_matchers: ["severity = info"]
			equal: ["namespace"]
		},
	]
	route: {
		receiver: "platform"
		group_by: ["alertname", "namespace"]
		group_wait:      "30s"
		group_interval:  "5m"
		repeat_interval: "12h"
		routes: [
			{
				receiver: "none"
				matchers: ["alertname =~ \"Watchdog|InfoInhibitor\""]
			},
			{
				receiver: "none"
				matchers: ["severity = info"]
			},
		]
	}
	receivers: [
		{name: "none"},
		{
			name: "platform"
			if M.receiver.kind == "slack" {
				slack_configs: [{
					api_url_file:  M.receiver.file
					send_resolved: true
					title:         "{{ .Status | toUpper }} on \(Cluster.name): {{ .GroupLabels.alertname }}"
					text:          "{{ range .Alerts }}*{{ .Labels.severity }}*{{ with .Labels.namespace }} in {{ . }}{{ end }}: {{ or .Annotations.description .Annotations.summary }}\n{{ end }}"
				}]
			}
			if M.receiver.kind == "email" {
				let E = M.receiver.settings
				email_configs: [{
					to:                 E.to
					from:               E.from
					smarthost:          E.smarthost
					auth_username:      E.username
					auth_password_file: M.receiver.file
					require_tls:        true
					send_resolved:      true
				}]
			}
		},
	]
}

// DroppedAPIServerSeries are the API server's largest families of buckets that
// no default rule reads. It serves about 200,000 lines on marina, most of them
// these.
let DroppedAPIServerSeries = "(apiserver_request_duration_seconds|apiserver_request_body_size_bytes|apiserver_response_sizes|apiserver_watch_events_sizes|apiserver_watch_events_dispatch_duration_seconds|apiserver_watch_cache_read_wait_seconds|apiserver_watch_list_duration_seconds|apiserver_storage_list_.*)_bucket"

// NamespacedRules are the rules of the operator's ClusterRole, by index, that
// the component gives it in a few namespaces alone, in place of the whole
// cluster: the chart's let it read, write and delete every Secret, ConfigMap,
// StatefulSet and Service. The operator needs them where a Prometheus or the
// Alertmanager is, which its flags name (Monitoring.operator.instances),
// and in kube-system for the kubelets' Service and EndpointSlices. A monitor
// that names a Secret in its own namespace would need a Role there. The patch
// tests each rule before it removes it, so a new chart's order fails the
// render.
let NamespacedRules = [
	{
		index: 13
		resources: ["endpointslices"]
		into: "kube-system"
		rule: {apiGroups: ["discovery.k8s.io"], resources: ["endpointslices"], verbs: ["get", "create", "list", "watch", "update", "delete"]}
	},
	{
		index: 7
		resources: ["services", "services/finalizers", "endpoints"]
		into: "both"
		rule: {apiGroups: [""], resources: ["services", "services/finalizers"], verbs: ["get", "create", "update", "delete"]}
	},
	{
		index: 6
		resources: ["pods"]
		into: "instances"
		rule: {apiGroups: [""], resources: ["pods"], verbs: ["list"]}
	},
	{
		index: 5
		resources: ["configmaps", "secrets"]
		into: "instances"
		rule: {apiGroups: [""], resources: ["configmaps", "secrets"], verbs: ["get", "list", "watch", "create", "update", "delete"]}
	},
	{
		index: 4
		resources: ["statefulsets"]
		into: "instances"
		rule: {apiGroups: ["apps"], resources: ["statefulsets"], verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]}
	},
]

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet passes on a cluster that
// does not take it.
holos: spec: tasks: {if Cluster.pins.kubePrometheusStack != _|_ {(#HelmTasks & {
	namespace: NS
	chart:     M.charts.stack
	values: {
		// prometheus-operator-crds holds them.
		crds: enabled:    false
		grafana: enabled: false

		// The chart's names, without its long release name.
		fullnameOverride:                   M.name
		cleanPrometheusOperatorObjectNames: true

		kubeControllerManager: enabled: false
		kubeScheduler: enabled:         false
		kubeProxy: enabled:             false
		kubeEtcd: enabled:              false

		defaultRules: {
			create: true
			// The rules on workloads and volumes are for the platform's
			// namespaces. A project's own alerts are the project's.
			appNamespacesOperator: "=~"
			appNamespacesTarget:   M.pattern
			rules: {
				kubeControllerManager:  false
				kubeSchedulerAlerting:  false
				kubeSchedulerRecording: false
				kubeProxy:              false
				etcd:                   false
				windows:                false
			}
		}

		// The default rules compare a rate over five minutes, so half a minute
		// is often enough, and the chart's ten seconds would triple the largest
		// source of series.
		kubelet: serviceMonitor: cAdvisorInterval: "30s"

		// The API server's own metrics are its most costly answer.
		kubeApiServer: serviceMonitor: {
			interval: "60s"
			metricRelabelings: [
				{
					action: "drop"
					sourceLabels: ["__name__"]
					regex: DroppedAPIServerSeries
				},
				// The chart's own, which thins the buckets that stay.
				{
					action: "drop"
					sourceLabels: ["__name__", "le"]
					regex: #"(etcd_request|apiserver_request_slo|apiserver_request_sli)_duration_seconds_bucket;(0\.15|0\.2|0\.3|0\.35|0\.4|0\.45|0\.6|0\.7|0\.8|0\.9|1\.25|1\.5|1\.75|2|3|3\.5|4|4\.5|6|7|8|9|15|20|40|45|50)(\.0)?"#
				},
			]
		}

		prometheusOperator: {
			fullnameOverride: M.operator.name
			image:            M.images.operator
			// The profiler is on the webhook's port, which any pod reaches.
			disablePprof: true
			// A Prometheus, an Alertmanager or an AlertmanagerConfig in any
			// other namespace is not the platform's, and the operator runs
			// nothing for it.
			prometheusInstanceNamespaces: M.operator.instances
			alertmanagerInstanceNamespaces: [NS]
			alertmanagerConfigNamespaces: [NS]
			thanosRulerInstanceNamespaces: [NS]
			prometheusConfigReloader: {
				image: M.images.configReloader
				resources: {
					requests: {cpu: "10m", memory: "32Mi"}
					limits: memory: "64Mi"
				}
			}
			resources: {
				requests: {cpu: "50m", memory: "128Mi"}
				limits: memory: "512Mi"
			}
			// The kubelets, which no Service selects, as EndpointSlices alone:
			// Kubernetes has deprecated Endpoints.
			kubeletEndpointsEnabled:     false
			kubeletEndpointSliceEnabled: true

			// The webhook, which refuses a PrometheusRule that does not parse.
			// Its certificate is the component's own, below, from the private
			// CA, not the chart's Job's or its Issuer's, and cainjector writes
			// the root into the configurations. Ignore: the operator checks each
			// rule again before it loads it, and a webhook that fails closed
			// would hold every sync of a rule while the operator restarts.
			tls: secretName: M.operator.secret
			admissionWebhooks: {
				failurePolicy: "Ignore"
				patch: enabled:       false
				certManager: enabled: false
				let Inject = {"cert-manager.io/inject-ca-from": "\(NS)/\(M.operator.certificate)"}
				mutatingWebhookConfiguration: annotations:   Inject
				validatingWebhookConfiguration: annotations: Inject
			}
		}

		prometheus: {
			// The scrapes of the kubelets, the API server and CoreDNS use the
			// pod's own token, which the kubelet renews, and not the chart's
			// default, a token Secret that never expires.
			serviceAccount: createTokenSecret: false
			controlPlaneScrapeClass: {
				enabled: true
				name:    "control-plane"
			}
			prometheusSpec: {
				image:    M.images.prometheus
				replicas: 1
				externalLabels: cluster: Cluster.name
				// The private CA's root, for a monitor of a component that serves
				// its metrics over TLS (Monitoring.caFile).
				configMaps: [PrivateCA.bundle]
				retention:            "\(S.metrics.retentionDays)d"
				retentionSize:        M.retentionSize
				serviceDiscoveryRole: "EndpointSlice"
				resources: {
					requests: {cpu: "200m", memory: S.metrics.memory.request}
					limits: memory: S.metrics.memory.limit
				}
				storageSpec: volumeClaimTemplate: spec: {
					storageClassName: Storage.defaultClass
					accessModes: ["ReadWriteOnce"]
					resources: requests: storage: S.metrics.volumeSize
				}

				// Every monitor and rule of the platform's namespaces, and none
				// of any other: a project's people may not add to what the
				// platform's Prometheus does.
				for KIND in ["serviceMonitor", "podMonitor", "probe", "rule", "scrapeConfig"] {
					"\(KIND)SelectorNilUsesHelmValues": false
					"\(KIND)NamespaceSelector":         M.selector
				}

				// Those of the Prometheus of the projects have its label.
				if M.projects.enabled for KIND in ["scrapeConfig", "rule"] {
					"\(KIND)Selector": matchExpressions: [{key: "prometheus", operator: "NotIn", values: [M.projects.name]}]
				}
			}
		}

		alertmanager: {
			config: AlertmanagerConfig
			// Templates of Slack and email messages are no Helm templates.
			tplConfig: false
			alertmanagerSpec: {
				image:     M.images.alertmanager
				replicas:  1
				retention: "120h"
				resources: {
					requests: {cpu: "10m", memory: "64Mi"}
					limits: memory: "256Mi"
				}
				storage: volumeClaimTemplate: spec: {
					storageClassName: Storage.defaultClass
					accessModes: ["ReadWriteOnce"]
					resources: requests: storage: S.alerts.volumeSize
				}
				// Alertmanager's own namespace alone may hold an
				// AlertmanagerConfig, by name, since an empty selector is every
				// namespace.
				alertmanagerConfigNamespaceSelector: matchLabels: "kubernetes.io/metadata.name": NS
				if M.receiver.kind != "none" {
					secrets: [M.receiver.settings.secret]
				}
			}
		}

		// What the objects of the cluster are, from the API server. It reads
		// neither Secrets nor ConfigMaps: their names are no metric that a rule
		// uses, and it then has no right to read one.
		"kube-state-metrics": {
			fullnameOverride: "kube-state-metrics"
			image:            M.images.kubeStateMetrics
			collectorsExclude: ["configmaps", "secrets"]
			resources: {
				requests: {cpu: "20m", memory: "128Mi"}
				limits: memory: "512Mi"
			}
		}

		// Each node's own counters. It listens on the node's address, which
		// every pod in the cluster reaches, so kube-rbac-proxy is in front of
		// it: only a token that may read services/node-exporter in its
		// namespace, as Prometheus's may, gets an answer.
		"prometheus-node-exporter": {
			fullnameOverride:  M.nodeExporter.name
			namespaceOverride: M.nodeExporter.namespace
			image: {
				// The chart adds -distroless itself.
				distroless: false
				tag:        M.images.nodeExporter.tag
				digest:     "sha256:\(M.images.nodeExporter.sha)"
			}
			resources: {
				requests: {cpu: "20m", memory: "32Mi"}
				limits: memory: "128Mi"
			}
			kubeRBACProxy: {
				enabled: true
				image:   M.images.kubeRBACProxy
				resources: {
					requests: {cpu: "10m", memory: "32Mi"}
					limits: memory: "128Mi"
				}
				containerSecurityContext: Restricted
			}
			prometheus: monitor: {
				scheme:          "https"
				bearerTokenFile: "/var/run/secrets/kubernetes.io/serviceaccount/token"
				// The proxy makes its own certificate when it starts.
				tlsConfig: insecureSkipVerify: true
			}
		}
	}

	resources: {
		Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce":                       "restricted"
		Namespace: (M.nodeExporter.namespace): metadata: labels: "pod-security.kubernetes.io/enforce": "privileged"

		// The webhook's serving certificate, from the private CA, for the
		// Service's cluster name, from its entry in PrivateCA.requesters
		// (components/private-ca.cue). The operator reads the files again when
		// the kubelet updates them.
		Certificate: (M.operator.certificate): {
			metadata: namespace: NS
			spec: {
				PrivateCA.requesters[NS][M.operator.certificate]
				secretName: M.operator.secret
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Always"
				}
				issuerRef: PrivateCA.issuerRef
			}
		}

		if M.projects.enabled {
			Namespace: (M.projects.namespace): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"
			NetworkPolicy: (M.projects.object): {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "app.kubernetes.io/name": "prometheus"
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": M.projects.namespace
							podSelector: matchLabels: M.projects.labels
						}]
						ports: [{protocol: "TCP", port: 9090}]
					}]
				}
			}
		}

		// The dashboard of the platform reads it through the reader, which asks
		// first who the person is (Perses.platform, components/perses.cue).
		if Perses.enabled {
			NetworkPolicy: (TelemetryReader.name): {
				metadata: namespace: NS
				spec: {
					podSelector: matchLabels: "app.kubernetes.io/name": "prometheus"
					policyTypes: ["Ingress"]
					ingress: [{
						from: [{
							namespaceSelector: matchLabels: "kubernetes.io/metadata.name": TelemetryReader.namespace
							podSelector: matchLabels: TelemetryReader.labels
						}]
						ports: [{protocol: "TCP", port: 9090}]
					}]
				}
			}
		}

		for INTO in list.Concat([M.operator.instances, ["kube-system"]]) {
			Role: "\(M.operator.name)-\(INTO)": {
				metadata: {
					name:      M.operator.name
					namespace: INTO
				}
				rules: [for R in NamespacedRules if R.into == "both" || (R.into == "kube-system") == (INTO == "kube-system") {R.rule}]
			}
			RoleBinding: "\(M.operator.name)-\(INTO)": {
				metadata: {
					name:      M.operator.name
					namespace: INTO
				}
				roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: M.operator.name}
				subjects: [{kind: "ServiceAccount", name: M.operator.name, namespace: NS}]
			}
		}

		// Prometheus and Alertmanager answer anyone who reaches them, with
		// every metric and every alert and with the right to silence one, so
		// only the namespace's own pods do. kubectl port-forward comes from
		// the node, which a policy does not hold.
		NetworkPolicy: "default-deny-ingress": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
			}
		}
		NetworkPolicy: "allow-same-namespace": {
			metadata: namespace: NS
			spec: {
				podSelector: {}
				policyTypes: ["Ingress"]
				ingress: [{from: [{podSelector: {}}]}]
			}
		}
		// The API server calls the webhook from a control plane node, which no
		// pod selector matches, so the port is open to any source. The port
		// answers an admission review and serves the operator's own metrics.
		NetworkPolicy: "allow-webhook": {
			metadata: namespace: NS
			spec: {
				podSelector: matchLabels: OperatorLabels
				policyTypes: ["Ingress"]
				ingress: [{ports: [{protocol: "TCP", port: 10250}]}]
			}
		}
	}

	// The receiver's key, copied from the platform's management project, where
	// the platform team makes it through the secrets manager.
	resources: {
		if M.receiver.kind != "none" {
			let R = M.receiver.settings
			(#ScopedSecretStore & {
				name:      "platform"
				namespace: NS
				secrets: [R.secret]
			}).resources
			ExternalSecret: (R.secret): {
				metadata: namespace: NS
				spec: {
					refreshInterval: "1h"
					secretStoreRef: {kind: "SecretStore", name: "platform"}
					target: creationPolicy: "Owner"
					data: [{secretKey: R.key, remoteRef: {key: R.secret, property: R.key}}]
				}
			}
		}
	}

	patches: [{
		// The chart checks the operator's certificate against the Service's
		// bare name, which the private CA may not sign for.
		target: {kind: "ServiceMonitor", name: M.operator.name}
		patch: json.Marshal([
			{op: "test", path: "/spec/endpoints/0/tlsConfig/serverName", value: M.operator.name},
			{op: "replace", path: "/spec/endpoints/0/tlsConfig/serverName", value: "\(M.operator.name).\(NS).svc"},
		])
	}, {
		target: {kind: "ClusterRole", name: M.operator.name}
		patch: json.Marshal([for R in NamespacedRules for O in [
			{op: "test", path: "/rules/\(R.index)/resources", value: R.resources},
			{op: "remove", path: "/rules/\(R.index)"},
		] {O}])
	}]
}).tasks
}}
