package holos

// The clusters the render worker renders and promotes, and the site each
// renders with (RenderWorker, components/render-worker.cue; docs/sites.md).
// They are values of whoever runs the worker, here the garage's, and a fork
// with clusters of its own changes this file alone.
RenderWorker: {
	targets: ["marina", "shipyard", "treasury", "ate1"]

	sites: marina:   "ssh://git@github.com/holos-run/garage-site.git"
	sites: shipyard: "ssh://git@github.com/holos-run/garage-site.git"
	sites: treasury: "ssh://git@github.com/holos-run/garage-site.git"
	sites: ate1:     "ssh://git@github.com/holos-run/garage-site.git"
}
