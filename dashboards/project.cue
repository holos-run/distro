package dashboards

project: #Dashboard & {
	name:        "project"
	title:       "Project"
	description: "This project as a whole: its apps, how much of its limits it uses, its volumes, its alerts and its logs."
	duration:    "6h"
	rows: [{
		title:  "Now"
		height: 4
		cols:   6
		panels: [
			#Stat & {
				#title:       "Pods that run"
				#description: "Apps on Agent Substrate have no pod of their own, so they are not in this number."
				#query:       #"sum(kube_pod_status_phase{phase="Running"}) or vector(0)"#
			},
			#Stat & {
				#title:       "Pods that wait"
				#description: "Pods that cannot start yet or that failed."
				#query:       #"sum(kube_pod_status_phase{phase=~"Pending|Failed|Unknown"}) or vector(0)"#
				#steps: [{value: 1, color: #warn}]
			},
			#Stat & {
				#title:       "Restarts and crashes"
				#description: "In the last 24 hours, of every app."
				#query:       "(sum(increase(kube_pod_container_status_restarts_total[24h])) or vector(0)) + (sum(increase(ate_actor_crashes_total[24h])) or vector(0))"
				#steps: [{value: 1, color: #warn}, {value: 10, color: #bad}]
			},
			#Stat & {
				#title:       "Alerts"
				#description: "Alerts of this project that fire now."
				#query:       #"count(ALERTS{alertstate="firing"}) or vector(0)"#
				#steps: [{value: 1, color: #bad}]
			},
			#Stat & {
				#title:       "Requests each second"
				#description: "To every app of the project, each second."
				#query:       "sum(rate(atenet_router_route_duration_seconds_count[5m])) or vector(0)"
				#decimals:    2
			},
			#Stat & {
				#title:       "Model cost"
				#description: "What the project's calls to models cost in the last 24 hours."
				#query:       "sum(increase(agentgateway_gen_ai_client_cost_usd_total[24h])) or vector(0)"
				#unit:        "usd"
				#decimals:    2
			},
		]
	}, {
		title:  "Limits and alerts"
		cols:   2
		height: 9
		panels: [
			#Table & {
				#title:       "How much of each limit is used"
				#description: "An owner raises a limit in the Holos console."
				#queries: [#Now & {
					#query: #"sort_desc(max by (resource) (kube_resourcequota{type="used"}) / (max by (resource) (kube_resourcequota{type="hard"}) > 0))"#
				}]
				#columns: [
					{name: "resource", header: "Limit"},
					{name: "value", header: "Used", format: {unit: "percent-decimal", decimalPlaces: 0}, align: "right", sort: "desc", width: 120, cellSettings: [
						{condition: {kind: "Range", spec: min: 0.9}, textColor: "#ffffff", backgroundColor: #bad},
						{condition: {kind: "Range", spec: {min: 0.75, max: 0.9}}, textColor: "#ffffff", backgroundColor: #warn},
					]},
				]
			},
			#Table & {
				#title:       "Alerts"
				#description: "From the project's own PrometheusRules. An empty table is good news, or a project with no rules."
				#queries: [#Now & {#query: "max by (alertname, severity, alertstate) (ALERTS)"}]
				#columns: [
					{name: "alertname", header: "Alert"},
					{name: "severity", header: "Severity", width: 120},
					{name: "alertstate", header: "State", width: 120},
				]
			},
		]
	}, {
		title: "Apps"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Requests each second by app"
				#description: "Each second, for the apps on Agent Substrate."
				#queries: [#Metric & {
					#query:  #"sum by (service_name) (rate(atenet_router_route_duration_seconds_count[$__rate_interval])) > 0"#
					#legend: "{{service_name}}"
				}]
			},
			#Chart & {
				#title:       "Requests each second that did not reach their app"
				#description: "By app and by the reason that the router gives."
				#queries: [#Metric & {
					#query:  #"sum by (service_name, ate_router_outcome) (rate(atenet_router_route_duration_seconds_count{ate_router_outcome!="ok"}[$__rate_interval])) > 0"#
					#legend: "{{service_name}} {{ate_router_outcome}}"
				}]
			},
			#Chart & {
				#title:       "CPU"
				#description: "In cores, of the ten apps and pods that use the most."
				#queries: [
					#Metric & {
						#query:  #"topk(10, sum by (pod) (rate(container_cpu_usage_seconds_total{container!=""}[$__rate_interval])))"#
						#legend: "{{pod}}"
					},
					#Metric & {
						#query:  "topk(10, sum by (service_name) (rate(ate_actor_stats_cpu_time_seconds_total[$__rate_interval])))"
						#legend: "{{service_name}}"
					},
				]
				#decimals: 3
			},
			#Chart & {
				#title:       "Memory"
				#description: "Of the ten apps and pods that use the most."
				#queries: [
					#Metric & {
						#query:  #"topk(10, sum by (pod) (container_memory_working_set_bytes{container!=""}))"#
						#legend: "{{pod}}"
					},
					#Metric & {
						#query:  "topk(10, sum by (service_name) (ate_actor_stats_memory_working_set_bytes))"
						#legend: "{{service_name}}"
					},
				]
				#unit:     "bytes"
				#decimals: 1
			},
		]
	}, {
		title: "Models and volumes"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Model cost each hour"
				#description: "In US dollars, by app."
				#queries: [#Metric & {
					#query:  "3600 * sum by (service_name) (rate(agentgateway_gen_ai_client_cost_usd_total[$__rate_interval]))"
					#legend: "{{service_name}}"
				}]
				#unit: "usd"
			},
			#Chart & {
				#title:       "How full each volume is"
				#description: "By PersistentVolumeClaim, of the volumes that a pod mounts."
				#queries: [#Metric & {
					#query:  "max by (persistentvolumeclaim) (kubelet_volume_stats_used_bytes / kubelet_volume_stats_capacity_bytes)"
					#legend: "{{persistentvolumeclaim}}"
				}]
				#unit:     "percent-decimal"
				#decimals: 0
				#max:      1
			},
		]
	}, {
		title: "Logs"
		cols:  1
		panels: [#LogCount & {
			#legend:      true
			#title:       "Log lines by app"
			#description: "How many lines each app wrote."
			#query:       #"* | copy "resource.attribute.service.name" as app | stats by (app) count() as lines"#
		}]
	}]
}
