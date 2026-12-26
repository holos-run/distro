package holos

import (
	"encoding/yaml"
	"list"
)

// temporal-worker-controller-crds is temporal-worker-controller's CRDs,
// temporal.io, from the release's temporal-worker-controller-crds chart
// (TemporalWorkerController, components/temporal-worker-controller.cue),
// ahead of the controller, which watches them, and the claims, which render
// a Connection. The chart holds nothing but the CRDs.
let K = TemporalWorkerController

// A cluster that names the component sets its pin (clusters.cue); the
// component renders only where it is set, so cue vet, which evaluates it for
// estuary, passes on a cluster that does not take it.
holos: spec: tasks: {if Cluster.pins.temporalWorkerController != _|_ {(#HelmTasks & {
	namespace: K.namespace
	chart:     K.charts.crds

	// Argo CD neither prunes nor deletes a CRD. Deleting one deletes every
	// object of its kind, so removing or renaming this component would
	// otherwise delete every claim's WorkerDeployments, and with their owner
	// references the Deployments of every worker version.
	patches: list.Concat([[{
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
	}], (#ProvidesPatches & {component: "temporal-worker-controller-crds"}).out])
}).tasks
}}
