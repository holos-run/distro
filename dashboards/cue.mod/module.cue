module: "go.holos.run/distro/dashboards@v0"
language: {
	version: "v0.17.0"
}
source: {
	kind: "self"
}
deps: {
	"github.com/perses/perses/cue@v0": {
		v: "v0.55.2"
	}
	"github.com/perses/plugins/logstable@v0": {
		v: "v0.4.2"
	}
	"github.com/perses/plugins/markdown@v0": {
		v: "v0.13.2"
	}
	"github.com/perses/plugins/prometheus@v0": {
		v: "v0.59.2"
	}
	"github.com/perses/plugins/statchart@v0": {
		v: "v0.15.2"
	}
	"github.com/perses/plugins/table@v0": {
		v: "v0.14.2"
	}
	"github.com/perses/plugins/timeserieschart@v0": {
		v: "v0.14.2"
	}
	"github.com/perses/plugins/victorialogs@v0": {
		v: "v0.5.2"
	}
	"github.com/perses/shared/cue@v0": {
		v: "v0.55.2"
	}
	"github.com/perses/spec/cue@v0": {
		v: "v0.3.0"
	}
}
