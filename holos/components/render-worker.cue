package holos

// RenderWorker is the render worker on the build cluster, shipyard (the
// Attested_Promotion planning project, the-render-worker-and-workflow-on-shipyard):
// a Temporal worker in a platform namespace, Promotion.worker.namespace,
// that renders a target cluster at a commit on main with cmd/render and
// promotes it with cmd/promote, as the workflow promote-<cluster>
// (images/render-worker, docs/render-worker.md). The render-worker component
// renders it on a cluster that names it, with temporal and its pin.
//
// It is a plain Deployment, not a claim's WorkerDeployment: the worker
// controller runs workers only in claim namespaces, next to the claim's
// people, and this worker holds the cosign key and the push tokens of every
// target. Two Deployments of one image, one per task queue, keep the code of
// a commit away from the key: render runs the commit's own cmd/render and
// holds only each target's candidates push token; promote runs the
// workflow and the image's own promote, and holds the key and the
// candidates read and trusted push tokens.
//
// Its Temporal identity is a claim's workers' (#WorkerIdentity, Temporal
// Q17's one client): a confidential Client temporal-worker-<namespace>, in
// a group that holds the worker and write roles on its own Temporal
// namespace, named for its Kubernetes namespace (Temporal.platform), and
// a token refreshed into a Secret every 5 minutes, which the worker reads
// again for every call.
//
// The tokens and the key are made by hand and are not in git
// (docs/promotion-registry.md): the copies of each target's robots,
// <target>-candidates-render, <target>-candidates-promote and
// <target>-trusted-promote, and promote-worker-key. The namespace keeps
// them: Argo CD neither prunes nor deletes it, and owns none of them.
//
// A site's overlay is not read yet: promote refuses a candidate rendered
// with a site directory, so the worker renders the distro alone, and holds
// no overlay credential. The seam is the render activity's checkout, which
// would fetch the site's repository beside the distro's with a read
// credential mounted like the tokens.
RenderWorker: {
	namespace: Promotion.worker.namespace

	// version and image are the worker's, from the cluster's pin
	// (pins.renderWorker), built by the Publish images workflow
	// (docs/forks.md, Images).
	version?: string
	image?:   string
	let P = Cluster.pins.renderWorker
	if P != _|_ {
		version: P.version
		image:   "ghcr.io/holos-run/render-worker:\(P.version)@\(P.digest)"
	}

	// source is the distro's repository, whose main the worker renders and
	// promotes: the garage's source, which promote's main-head gate reads
	// with git ls-remote.
	source: upstream.repoURL

	// targets are the clusters the worker renders and promotes, each a
	// cluster that promotes (Promotion.enabled there) and whose robots'
	// tokens are copied here by hand. A target's private root, from
	// ClusterRoots, is trusted for its Quay alone.
	targets: ["marina"]

	// temporal is the worker's Temporal identity and namespace, a claim's
	// in shape, with its group under /platform rather than /projects.
	temporal: Temporal.#Claim & {
		name: namespace
		worker: group: path: "platform/render/temporal/workers"
	}

	// The two workers, one per task queue (images/render-worker).
	workers: {
		render: {
			name: "render-worker-render"
			// Each target's candidates push robot.
			robots: [for T in targets {"\(T)-candidates-render"}]
			resources: {
				requests: {cpu: "500m", memory: "1Gi"}
				limits: memory: "6Gi"
			}
		}
		promote: {
			name: "render-worker-promote"
			// Each target's candidates read robot and trusted push robot.
			robots: [for T in targets for R in ["candidates-promote", "trusted-promote"] {"\(T)-\(R)"}]
			// The cosign key, made by cosign generate-key-pair k8s://.
			key: "promote-worker-key"
			resources: {
				requests: {cpu: "200m", memory: "256Mi"}
				limits: memory: "2Gi"
			}
		}
	}

	// roots is the ConfigMap of the targets' private roots.
	roots: "render-worker-roots"
}
