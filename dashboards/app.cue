package dashboards

import (
	promQLVariable "github.com/perses/plugins/prometheus/sdk/cue/variable/promql"
)

// The pods of the app that the viewer picked, by what owns them, as _apps names
// them. The names of pods do not tell: a pod of the database web-db starts with web.
_ofApp: #"and on (pod) (kube_pod_owner{owner_kind="ReplicaSet",owner_name=~"$app-[^-]+"} or kube_pod_owner{owner_kind!="ReplicaSet",owner_name="$app"})"#

// The names of the apps come from the metrics, not from the logs: a viewer of
// the project may read the first and not the second.
_apps: #"""
	group by (app) (
	  label_replace({__name__=~"atenet_router_route_duration_seconds_count|ate_actor_stats_cpu_time_seconds_total|agentgateway_requests_total",service_name!=""}, "app", "$1", "service_name", "(.+)")
	  or label_replace(kube_pod_owner{owner_kind="ReplicaSet"}, "app", "$1", "owner_name", "(.+)-[^-]+")
	  or label_replace(kube_pod_owner{owner_kind!~"ReplicaSet|Node|<none>",owner_name!=""}, "app", "$1", "owner_name", "(.+)")
	)
	"""#

app: #Dashboard & {
	name:        "app"
	title:       "App"
	description: "One app of this project: its requests, its CPU and memory, what it uses of a model, and its logs."
	duration:    "6h"
	variables: [(promQLVariable & {
		#name: "app"
		#display: {name: "App", description: "An app that this project runs"}
		#label: "app"
		#query: _apps
		#sort:  "alphabetical-asc"
	}).variable]
	rows: [{
		title:  "Now"
		height: 4
		cols:   6
		panels: [
			#Stat & {
				#title:       "Requests each second"
				#description: "Requests to the app each second, through the platform's router. An app that runs as plain pods has no number here."
				#query:       #"sum(rate(atenet_router_route_duration_seconds_count{service_name="$app"}[5m]))"#
				#decimals:    2
			},
			#Stat & {
				#title:       "Not reached"
				#description: "The part of the requests that the router could not bring to the app. An error that the app itself answers with is not in this number."
				#query:       #"(sum(rate(atenet_router_route_duration_seconds_count{service_name="$app",ate_router_outcome!="ok"}[5m])) or vector(0)) / (sum(rate(atenet_router_route_duration_seconds_count{service_name="$app"}[5m])) > 0)"#
				#unit:        "percent-decimal"
				#decimals:    1
				#steps: [{value: 0.01, color: #warn}, {value: 0.05, color: #bad}]
			},
			#Stat & {
				#title:       "Time to reach the app"
				#description: "The slowest 5% of requests waited longer than this before they reached the app. It includes the time to wake the app, and not the time the app takes to answer."
				#query:       #"histogram_quantile(0.95, sum by (le) (rate(atenet_router_route_duration_seconds_bucket{service_name="$app"}[15m]))) >= 0"#
				#unit:        "seconds"
				#decimals:    3
			},
			#Stat & {
				#title:       "Restarts and crashes"
				#description: "In the last 24 hours."
				#query:       "(sum(increase(kube_pod_container_status_restarts_total[24h]) \(_ofApp)) or vector(0)) + (sum(increase(ate_actor_crashes_total{service_name=\"$app\"}[24h])) or vector(0))"
				#steps: [{value: 1, color: #warn}, {value: 5, color: #bad}]
			},
			#Stat & {
				#title:       "Memory"
				#description: "What the app uses now. An app that sleeps uses none."
				#query:       "(sum(container_memory_working_set_bytes{container!=\"\"} \(_ofApp)) or vector(0)) + (sum(ate_actor_stats_memory_working_set_bytes{service_name=\"$app\"}) or vector(0))"
				#unit:        "bytes"
				#decimals:    1
			},
			#Stat & {
				#title:       "Model cost"
				#description: "What the app's calls to models cost in the last 24 hours."
				#query:       #"sum(increase(agentgateway_gen_ai_client_cost_usd_total{service_name="$app"}[24h])) or vector(0)"#
				#unit:        "usd"
				#decimals:    2
			},
		]
	}, {
		title: "Requests"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Requests each second by outcome"
				#description: "\"ok\" means that the router brought the request to the app, whatever the app then answered."
				#queries: [#Metric & {
					#query:  #"sum by (ate_router_outcome) (rate(atenet_router_route_duration_seconds_count{service_name="$app"}[$__rate_interval]))"#
					#legend: "{{ate_router_outcome}}"
				}]
			},
			#Chart & {
				#title:       "Time to reach the app"
				#description: "Half of the requests, and 95% of them, reached the app within this time. A high line is most often the app that wakes."
				#queries: [
					#Metric & {
						#query:  #"histogram_quantile(0.5, sum by (le) (rate(atenet_router_route_duration_seconds_bucket{service_name="$app"}[$__rate_interval]))) >= 0"#
						#legend: "half"
					},
					#Metric & {
						#query:  #"histogram_quantile(0.95, sum by (le) (rate(atenet_router_route_duration_seconds_bucket{service_name="$app"}[$__rate_interval]))) >= 0"#
						#legend: "95%"
					},
				]
				#unit:     "seconds"
				#decimals: 3
			},
		]
	}, {
		title: "CPU and memory"
		cols:  2
		panels: [
			#Chart & {
				#title:       "CPU"
				#description: "In cores: 1 is one core used all the time."
				#queries: [
					#Metric & {
						#query:  "sum by (pod) (rate(container_cpu_usage_seconds_total{container!=\"\"}[$__rate_interval]) \(_ofApp))"
						#legend: "{{pod}}"
					},
					#Metric & {
						#query:  #"sum by (service_name) (rate(ate_actor_stats_cpu_time_seconds_total{service_name="$app"}[$__rate_interval]))"#
						#legend: "{{service_name}}"
					},
				]
				#decimals: 3
			},
			#Chart & {
				#title:       "Memory"
				#description: "A gap is a time when the app slept."
				#queries: [
					#Metric & {
						#query:  "sum by (pod) (container_memory_working_set_bytes{container!=\"\"} \(_ofApp))"
						#legend: "{{pod}}"
					},
					#Metric & {
						#query:  #"sum by (service_name) (ate_actor_stats_memory_working_set_bytes{service_name="$app"})"#
						#legend: "{{service_name}}"
					},
				]
				#unit:     "bytes"
				#decimals: 1
			},
		]
	}, {
		title: "Models"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Tokens each minute"
				#description: "By model and by the kind of token."
				#queries: [#Metric & {
					#query:  #"60 * sum by (gen_ai_request_model, gen_ai_token_type) (rate(agentgateway_gen_ai_client_token_usage_sum{service_name="$app"}[$__rate_interval]))"#
					#legend: "{{gen_ai_request_model}} {{gen_ai_token_type}}"
				}]
				#decimals: 0
			},
			#Chart & {
				#title:       "Cost each hour"
				#description: "In US dollars, by model."
				#queries: [#Metric & {
					#query:  #"3600 * sum by (gen_ai_request_model) (rate(agentgateway_gen_ai_client_cost_usd_total{service_name="$app"}[$__rate_interval]))"#
					#legend: "{{gen_ai_request_model}}"
				}]
				#unit: "usd"
			},
		]
	}, {
		title:  "Logs"
		cols:   1
		height: 6
		panels: [#LogCount & {
			#title:       "Log lines"
			#description: "How many lines the app wrote."
			#query:       #""resource.attribute.service.name":="$app" | stats count() as lines"#
		}]
	}, {
		title:  "Log lines"
		cols:   1
		height: 14
		panels: [#Logs & {
			#title:       "The newest lines"
			#description: "Select a line for its fields, such as the pod and the stream."
			#query:       #""resource.attribute.service.name":="$app""#
		}]
	}]
}
