package holos

// renderWorkers are the clusters that each render worker renders and promotes, by
// the cluster that the worker runs on, with each one's Quay host and the site that
// it renders with (RenderWorker, components/render-worker.cue; docs/sites.md). They
// are values of whoever runs the worker, so a site that owns the worker's cluster
// has them in its own files, as the garage does.
renderWorkers: [CLUSTER=string]: {
	targets: [...string]
	registries: [string]: string
	sites: [string]:      string
}

// The example cluster renders itself. Its site's repository is an example name.
renderWorkers: estuary: {
	targets: ["estuary"]

	registries: estuary: "quay.estuary.example.internal"

	sites: estuary: "ssh://git@github.com/example/coast-site.git"
}
