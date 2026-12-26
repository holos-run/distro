package holos

// renderWorkers are the clusters that each render worker renders and promotes, by
// the cluster that the worker runs on, with each one's Quay host and the site that
// it renders with (RenderWorker, components/render-worker.cue; docs/sites.md). They
// are values of whoever runs the worker: shipyard's are the garage's, and a fork
// with clusters of its own changes this file alone.
renderWorkers: [CLUSTER=string]: {
	targets: [...string]
	registries: [string]: string
	sites: [string]:      string
}

renderWorkers: shipyard: {
	targets: ["marina", "shipyard", "treasury", "ate1"]

	registries: {
		marina:   "quay.marina.bank.internal"
		shipyard: "quay.shipyard.bank.internal"
		treasury: "quay.treasury.bank.internal"
		ate1:     "quay.ate1.bank.internal"
	}

	sites: marina:   "ssh://git@github.com/holos-run/garage-site.git"
	sites: shipyard: "ssh://git@github.com/holos-run/garage-site.git"
	sites: treasury: "ssh://git@github.com/holos-run/garage-site.git"
	sites: ate1:     "ssh://git@github.com/holos-run/garage-site.git"
}

// The example cluster renders itself. Its site's repository is an example name.
renderWorkers: estuary: {
	targets: ["estuary"]

	registries: estuary: "quay.estuary.example.internal"

	sites: estuary: "ssh://git@github.com/example/coast-site.git"
}
