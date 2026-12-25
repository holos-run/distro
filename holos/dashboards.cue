@extern(embed)
package holos

// Dashboards are the specs of the dashboards that come with the capability
// telemetry (Perses, components/perses.cue). They are written in CUE with
// Perses' own library in ../dashboards, a module of its own, so that no package
// here loads Perses' schemas. `go generate ./...` writes the files, and CI fails
// when one differs from its source.
Dashboards: {
	app:      _ @embed(file=dashboards/app.json)
	project:  _ @embed(file=dashboards/project.json)
	platform: _ @embed(file=dashboards/platform.json)
}
