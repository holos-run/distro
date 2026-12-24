package holos

import "encoding/yaml"

// prometheus-operator-crds is the Prometheus Operator's CRDs,
// monitoring.coreos.com, from the prometheus-community chart that holds nothing
// else (Monitoring, components/monitoring.cue), ahead of the components that
// render a ServiceMonitor or a PodMonitor and of kube-prometheus-stack, whose
// operator watches them.

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet passes on a cluster that
// does not take it.
holos: spec: tasks: {if Cluster.pins.kubePrometheusStack != _|_ {(#HelmTasks & {
	namespace: Monitoring.namespace
	chart:     Monitoring.charts.crds

	// Argo CD neither prunes nor deletes a CRD. Deleting one deletes every
	// object of its kind, the Prometheus among them, so removing or renaming
	// this component would otherwise take the monitoring down with it.
	patches: [{
		target: {
			group: "apiextensions.k8s.io"
			kind:  "CustomResourceDefinition"
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: "any"
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
		})
	}]
}).tasks
}}
