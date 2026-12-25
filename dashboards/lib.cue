// The dashboards that the platform gives with the telemetry capability,
// written with Perses' own CUE library: one for an app, one for a project and
// one for the platform. This directory is a CUE module of its own, outside
// holos/, so the render does not load Perses' schemas. `go generate ./...` in
// holos/ writes the spec of each one to holos/dashboards/, which the render
// embeds.
//
// No query here names a project. A dashboard reads the data sources of the
// Perses project it is in, and the telemetry reader behind them adds the
// project to each query.
package dashboards

import (
	"strings"

	dash "github.com/perses/spec/cue/dashboard"
	dashboardBuilder "github.com/perses/perses/cue/dac-utils/dashboard"
	panelGroupBuilder "github.com/perses/perses/cue/dac-utils/panelgroup"
	promQuery "github.com/perses/plugins/prometheus/schemas/prometheus-time-series-query:model"
	logsQuery "github.com/perses/plugins/victorialogs/schemas/queries/victorialogs-log-query:model"
	logsSeries "github.com/perses/plugins/victorialogs/schemas/queries/victorialogs-time-series-query:model"
	timeSeries "github.com/perses/plugins/timeserieschart/schemas:model"
	statChart "github.com/perses/plugins/statchart/schemas:model"
	tablePanel "github.com/perses/plugins/table/schemas:model"
	logsTable "github.com/perses/plugins/logstable/schemas:model"
)

// #Dashboard is a dashboard as its parts: each row is one line of panels.
#Dashboard: {
	name:        string
	title:       string
	description: string
	duration:    string
	variables: [...dash.#Variable]
	rows: [...{
		title:  string
		height: number | *8
		cols:   number
		panels: [...dash.#Panel]
	}]

	_name=name:               _
	_title=title:             _
	_description=description: _
	_duration=duration:       _
	_variables=variables:     _
	_rows=rows:               _

	resource: dashboardBuilder & {
		#name: _name
		#display: {name: _title, description: _description}
		#duration:        _duration
		#refreshInterval: "1m"
		#variables:       _variables
		#panelGroups: {for i, r in _rows {"\(i)": panelGroupBuilder & {
			#groupIndex: i
			#title:      r.title
			#cols:       r.cols
			#height:     r.height
			#panels:     r.panels
		}}}
	}
}

// #Metric is one PromQL query. legend names a series from its labels.
#Metric: {
	#query:  string
	#legend: string | *""
	kind:    "TimeSeriesQuery"
	spec: plugin: promQuery & {spec: {
		query: strings.TrimSpace(#query)
		if #legend != "" {seriesNameFormat: #legend}
	}}
}

// #Now is a PromQL query of this moment, for a table.
#Now: {
	#query: string
	kind:   "TimeSeriesQuery"
	spec: plugin: promQuery & {spec: {
		query:   strings.TrimSpace(#query)
		instant: true
	}}
}

// #Chart draws series over time.
#Chart: {
	#title:       string
	#description: string
	#queries: [...]
	#unit?:    string
	#decimals: number | *2
	#stack:    bool | *false
	#max:      number | *0

	// A list beside the chart scrolls, and one below it shows a line or two.
	#legendAt: "bottom" | *"right"

	kind: "Panel"
	spec: {
		display: {name: #title, description: #description}
		queries: #queries
		plugin: timeSeries & {spec: {
			legend: {position: #legendAt, mode: "list", size: "small"}
			yAxis: {
				format: {unit: [if #unit != _|_ {#unit}, "decimal"][0], decimalPlaces: #decimals}
				min: 0
				if #max > 0 {max: #max}
			}
			visual: {
				display:      "line"
				lineWidth:    1.5
				connectNulls: false
				if #stack {stack: "all", areaOpacity: 0.3}
				if !#stack {areaOpacity: 0}
			}
		}}
	}
}

// The colours of a threshold.
#good: "#2e7d32"
#warn: "#b26a00"
#bad:  "#c62828"

// #Stat shows one number. warn and bad are where its colour changes.
#Stat: {
	#title:       string
	#description: string
	#query:       string
	#unit?:       string
	#decimals:    number | *0

	let q = #query
	#steps: [...{value: number, color: string}] | *[]

	kind: "Panel"
	spec: {
		display: {name: #title, description: #description}
		queries: [#Metric & {#query: q}]
		plugin: statChart & {spec: {
			calculation: "last-number"
			format: {unit: [if #unit != _|_ {#unit}, "decimal"][0], decimalPlaces: #decimals}
			legendMode: "off"
			if len(#steps) > 0 {thresholds: {mode: "absolute", defaultColor: #good, steps: #steps}}
		}}
	}
}

// #Table lists what is so at this moment, one row for each series.
#Table: {
	#title:       string
	#description: string
	#queries: [...]
	#columns: [...]
	#merge: bool | *false

	kind: "Panel"
	spec: {
		display: {name: #title, description: #description}
		queries: #queries
		plugin: tablePanel & {spec: {
			density:             "compact"
			enableSorting:       true
			pagination:          true
			defaultColumnHidden: true
			if #merge {transforms: [{kind: "MergeSeries", spec: {}}]}
			columnSettings: #columns
		}}
	}
}

// Said on each panel that reads logs, since a viewer sees an error there.
#logsAreFor: "Only the owners and the editors of a project may read its logs. A viewer sees an error here."

// #LogCount counts log lines over time. A series has the names and the values
// of the fields that the query groups by, such as app=web, and the legend cuts
// a long one off: give a field a short name. A query with no group has one
// series with no name, and needs no legend.
#LogCount: {
	#legend:      bool | *false
	#title:       string
	#description: string
	#query:       string

	kind: "Panel"
	spec: {
		display: {name: #title, description: #description + " " + #logsAreFor}
		queries: [{kind: "TimeSeriesQuery", spec: plugin: logsSeries & {spec: query: #query}}]
		plugin: timeSeries & {spec: {
			if #legend {legend: {position: "right", mode: "list", size: "small"}}
			yAxis: {format: {unit: "decimal", decimalPlaces: 0}, min: 0}
			visual: {display: "bar", stack: "all"}
		}}
	}
}

// #Logs lists the log lines themselves.
#Logs: {
	#title:       string
	#description: string
	#query:       string

	kind: "Panel"
	spec: {
		display: {name: #title, description: #description + " " + #logsAreFor}
		queries: [{kind: "LogQuery", spec: plugin: logsQuery & {spec: query: #query}}]
		plugin: logsTable & {spec: {showTime: true, allowWrap: true, enableDetails: true}}
	}
}
