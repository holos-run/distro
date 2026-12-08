package holos

import "list"

// RenderWorker is the render worker on the build cluster, shipyard (the
// Attested_Promotion planning project, the-render-worker-and-workflow-on-shipyard):
// a Temporal worker in a platform namespace, Promotion.worker.namespace,
// that renders a target cluster at a commit on main with cmd/render and
// promotes it with cmd/promote, as the workflow promote-<cluster>
// (images/render-worker, docs/render-worker.md). The render-worker component
// renders it on a cluster that names it, with temporal and its pin.
//
// The promote worker is a plain Deployment, not a claim's WorkerDeployment:
// the worker controller runs workers only in claim namespaces, next to the
// claim's people, and this worker holds the cosign key and the push tokens
// of every target. It runs the workflow and every activity from its own
// image. The code of a commit runs only in a render Job, one per render,
// which the promote worker starts from the template below once promote
// check-source passed the commit: a new pod, with a new workspace, each
// target's candidates push token, no Temporal token and no Kubernetes API
// token, never on the promote worker's node. promote then checks every
// file the render pushed against the committed render.
//
// Its Temporal identity is a claim's workers' (#WorkerIdentity, Temporal
// Q17's one client): a confidential Client temporal-worker-<namespace>, in
// a group that holds the worker and write roles on its own Temporal
// namespace, named for its Kubernetes namespace (Temporal.platform), and
// a token refreshed into a Secret every 5 minutes, which only the promote
// worker mounts.
//
// The tokens and the key are made by hand and are not in git
// (docs/promotion-registry.md): the copies of each target's robots,
// <target>-candidates-render, <target>-candidates-promote and
// <target>-trusted-promote, and promote-worker-key. The namespace keeps
// them: Argo CD neither prunes nor deletes it, and owns none of them.
//
// A site's overlay is not read yet: promote refuses a candidate rendered
// with a site directory, so the worker renders the distro alone, and holds
// no overlay credential. The seam is the render Job's clone, which would
// fetch the site's repository beside the distro's with a read credential
// mounted like the tokens.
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

	// registries is each target's Quay host, which promote's --registry
	// names: the worker's, never the candidate's.
	registries: {for T in targets {(T): "quay.\(clusters[T].ingressDomain)"}}

	// temporal is the worker's Temporal identity and namespace, a claim's
	// in shape, with its group under /platform rather than /projects.
	temporal: Temporal.#Claim & {
		name: namespace
		worker: group: path: "platform/render/temporal/workers"
	}

	// promote is the worker: the workflow, check-source, the render Jobs
	// and promote.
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

	// render is a render Job's pod: the commit's own cmd/render.
	render: {
		name: "render-worker-render"
		// Each target's candidates push robot.
		robots: [for T in targets {"\(T)-candidates-render"}]
		resources: {
			requests: {cpu: "500m", memory: "1Gi"}
			limits: memory: "6Gi"
		}
		// A render that runs longer is killed, its pod with it.
		deadline: 2400
	}

	// roots is the ConfigMap of the targets' private roots, and job the
	// ConfigMap of the render Job's template.
	roots: "render-worker-roots"
	job:   "render-worker-job"

	// egress is what each pod may reach, by name, on 443: GitHub for the
	// clone and main's head, each target's Quay, and for promote the GitHub
	// API, ghcr.io and the attestation store verify-pins reads and the
	// Sigstore TUF roots gh verifies with; for a render, Go's module proxy,
	// the Cloud Storage host it redirects some module zips to, and the
	// checksum database. Temporal's frontend, the ingress gateway, and
	// the Kubernetes API are reached by identity, not by name.
	egress: {
		let Quays = [for T in targets {registries[T]}]
		promote: list.Concat([Quays, [
			"github.com",
			"api.github.com",
			"ghcr.io",
			"pkg-containers.githubusercontent.com",
			"tmaproduction.blob.core.windows.net",
			"tuf-repo-cdn.sigstore.dev",
			"tuf-repo.github.com",
		]])
		render: list.Concat([Quays, [
			"github.com",
			"proxy.golang.org",
			"storage.googleapis.com",
			"sum.golang.org",
		]])
	}
}
