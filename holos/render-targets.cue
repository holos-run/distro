package holos

// renderWorkers are the clusters that each render worker renders and promotes, by
// the cluster that the worker runs on, and the site that each renders with
// (RenderWorker, components/render-worker.cue; docs/sites.md). They are values of
// whoever runs the worker: shipyard's are the garage's, and a fork with clusters of
// its own changes this file alone.
renderWorkers: [CLUSTER=string]: {
	targets: [...string]
	sites: [string]: string
}

renderWorkers: shipyard: {
	targets: ["marina", "shipyard", "treasury", "ate1"]

	sites: marina:   "ssh://git@github.com/holos-run/garage-site.git"
	sites: shipyard: "ssh://git@github.com/holos-run/garage-site.git"
	sites: treasury: "ssh://git@github.com/holos-run/garage-site.git"
	sites: ate1:     "ssh://git@github.com/holos-run/garage-site.git"
}

// The example cluster renders itself. Its site's repository is an example name.
renderWorkers: estuary: {
	targets: ["estuary"]

	sites: estuary: "ssh://git@github.com/example/coast-site.git"
}
