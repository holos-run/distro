package holos

// metrics-server serves the resource metrics API, metrics.k8s.io, which
// kubectl top and the HorizontalPodAutoscaler read. It scrapes the CPU and
// memory of each node and pod from every kubelet's /metrics/resource, keeps
// only the latest values, and registers the APIService
// v1beta1.metrics.k8s.io, so the API server forwards the group to it.
//
// The chart is the project's, at
// https://kubernetes-sigs.github.io/metrics-server/, and the image the
// pinned one (Cluster.pins.metricsServer): chart 3.14.0 runs metrics-server
// 0.9.0.
let Pins = Cluster.pins.metricsServer

// MetricsServerNamespace is kube-system, the chart's usual home, beside the
// other cluster add-ons Talos's API server already trusts.
MetricsServerNamespace: "kube-system"

holos: spec: artifacts: [(#HelmArtifact & {
	namespace: MetricsServerNamespace
	chart: {
		name:    "metrics-server"
		version: Pins.chart
		release: "metrics-server"
		repository: {
			name: "metrics-server"
			url:  "https://kubernetes-sigs.github.io/metrics-server/"
		}
	}
	values: {
		fullnameOverride: "metrics-server"
		image: {
			repository: "registry.k8s.io/metrics-server/metrics-server"
			tag:        "\(Pins.version)@\(Pins.digest)"
		}
		// A Talos kubelet serves a self-signed certificate unless the
		// machine config sets rotate-server-certificates, which the garage's
		// does not, so no CA can verify it. metrics-server still
		// authenticates to each kubelet with its service account token, and
		// reaches it by the node's InternalIP on the node network, the chart's
		// default --kubelet-preferred-address-types.
		args: ["--kubelet-insecure-tls"]
	}
}).artifact]
