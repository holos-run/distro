package holos

import "strings"

// TemporalWorkerController is temporalio's temporal-worker-controller on a
// cluster that names it (the Temporal planning project): the names the
// temporal-worker-controller-crds and temporal-worker-controller components
// and the claims that opt in to Temporal share. A claim's people write a
// WorkerDeployment in the claim's namespace; the controller rolls each
// change of its pod template out as a new version, a Deployment of its own,
// and drives Temporal's worker deployment versioning (current and ramping
// versions, draining and sunset) through the claim's Connection, which the
// platform renders and the claim's people cannot write.
//
// Where the cluster's Temporal is the system instance (Temporal.system), the
// controller serves the platform's workers alone. It then watches only their
// namespaces (watched), and holds no right on a Secret or a Deployment
// elsewhere. A project there writes a WorkerDeployment with the capability
// temporal, which a program of its own serves (Capabilities.temporal.workers).
// The component renders each of the namespaces of watched too, with the worker's
// identity and Connection.
//
// To bump a cluster, set its pins.temporalWorkerController to the release's
// version, the two charts' version, which they number apart from the
// release, the image's index digest and the charts' digests, re-read the
// chart's values.yaml, templates/rbac.yaml and templates/webhook.yaml against
// the component's values, patches and roles, and the CRDs against the
// claims' Connection, and re-render: holos pulls the charts by version into
// the components' vendor/ caches, which are committed.
TemporalWorkerController: {
	// version is the release's, without its v, and chart the version of
	// its two charts.
	version?: string
	chart?:   string

	// registry is the Docker Hub namespace of the image and of both OCI
	// charts.
	registry: "docker.io/temporalio"

	// charts are the release's two OCI charts, as a component's chart
	// takes them, each with its Helm release. The digests are for the
	// reader, in chartDigests: holos pulls by version.
	charts: {
		crds: {
			name:     "oci://\(registry)/temporal-worker-controller-crds"
			version?: string
			release:  "\(TemporalWorkerController.release)-crds"
		}
		controller: {
			name:     "oci://\(registry)/temporal-worker-controller"
			version?: string
			release:  TemporalWorkerController.release
		}
	}
	image: {
		repository: "\(registry)/temporal-worker-controller"
		tag?:       string
	}

	// namespace holds the controller, outside the mesh: it reaches the API
	// server and the frontend's public address through the ingress gateway,
	// over TLS, and the API server reaches its webhook. release is the Helm
	// release, which the chart names everything after: <release>-manager,
	// <release>-webhook-service, <release>-service-account.
	namespace:      "temporal-worker-controller"
	release:        "temporal-worker-controller"
	serviceAccount: "\(release)-service-account"

	// watched are the namespaces the controller watches, or none for every one.
	watched: [if Temporal.system {Temporal.previews.name}]

	// webhook is the webhook's Service, by the name the API server dials,
	// the Certificate the chart's configurations take their caBundle from
	// (cert-manager's inject-ca-from), named as the chart names its own, and
	// the Secret the chart's Deployment mounts its serving certificate from
	// (webhook.certSecretName, the chart's default).
	webhook: {
		service:     "\(release)-webhook-service"
		certificate: "\(release)-serving-cert"
		secret:      "webhook-server-cert"
	}

	// group is the API group of every kind of the CRDs. tenantKinds are the
	// kinds a claim's people write, by resource, which the component
	// aggregates into admin and edit, and into view to read; platformKinds
	// the kinds that hold where a worker dials and with which credentials,
	// which the platform renders and nothing aggregates a write of. The
	// deprecated TemporalWorkerDeployment and TemporalConnection, which
	// 1.15.0 still serves, are in neither: no claim's people get them.
	group: "temporal.io"
	tenantKinds: ["workerdeployments", "workerresourcetemplates"]
	platformKinds: ["connections", "clusterconnections", "temporalconnections"]

	// The versions, from the cluster's pin, which only a cluster that names
	// the components sets (clusters.cue): elsewhere they are left open, and
	// the components render nothing.
	let P = Cluster.pins.temporalWorkerController
	if P != _|_ {
		version: P.version
		chart:   P.chart
		charts: crds: version:       P.chart
		charts: controller: version: P.chart
		chartDigests: P.charts
		image: tag: "v\(version)@\(P.digest)"
	}
}

// A WorkerDeployment and a WorkerResourceTemplate are contract kinds
// (Contracts, components/console-project-root.cue) where the cluster runs
// the controller for its projects: the chart's editor role of each aggregates
// into admin (components/temporal-worker-controller).
if Cluster.pins.temporalWorkerController != _|_ && Cluster.temporal.instance == "shared" {
	for KIND, R in {WorkerDeployment: "workerdeployments", WorkerResourceTemplate: "workerresourcetemplates"} {
		Contracts: (KIND): {
			group:     TemporalWorkerController.group
			resource:  R
			adminRole: "\(TemporalWorkerController.release)-\(TemporalWorkerController.namespace)-\(strings.ToLower(KIND))-editor-role"
			// The webhook of a WorkerResourceTemplate asks whether its
			// writer may create the object it embeds, and Argo CD may
			// create any. A WorkerDeployment makes Deployments, which the
			// owners make themselves.
			git: KIND == "WorkerDeployment"
		}
	}
}

// With the capability temporal, a project's people write a WorkerDeployment,
// whichever way the project was claimed. The rules of the kind
// (components/temporal-worker-controller/projects.cue) hold its pod template, for
// Argo CD too.
if Capabilities.temporal.enabled {
	Contracts: WorkerDeployment: {
		group:     Capabilities.temporal.workers.kind.group
		resource:  Capabilities.temporal.workers.kind.resource
		adminRole: "capability-\(Capabilities.temporal.capability)-edit"
		git:       true
	}
}
