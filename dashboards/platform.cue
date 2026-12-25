package dashboards

platform: #Dashboard & {
	name:        "platform"
	title:       "Platform"
	description: "The cluster, for the platform's owners: its nodes, its API server, its volumes, Agent Substrate and what each project uses."
	duration:    "6h"
	rows: [{
		title:  "Now"
		height: 4
		cols:   6
		panels: [
			#Stat & {
				#title:       "Nodes not ready"
				#description: "Nodes whose Ready condition is not true."
				#query:       #"count(kube_node_info) - sum(kube_node_status_condition{condition="Ready",status="true"})"#
				#steps: [{value: 1, color: #bad}]
			},
			#Stat & {
				#title:       "Alerts"
				#description: "Warnings and critical alerts that fire now."
				#query:       #"count(ALERTS{alertstate="firing",severity=~"warning|critical"}) or vector(0)"#
				#steps: [{value: 1, color: #bad}]
			},
			#Stat & {
				#title:       "Targets down"
				#description: "What Prometheus scrapes and cannot reach."
				#query:       "count(up == 0) or vector(0)"
				#steps: [{value: 1, color: #warn}]
			},
			#Stat & {
				#title:       "CPU"
				#description: "Of all the nodes together."
				#query:       #"1 - avg(rate(node_cpu_seconds_total{mode="idle"}[5m]))"#
				#unit:        "percent-decimal"
				#steps: [{value: 0.7, color: #warn}, {value: 0.9, color: #bad}]
			},
			#Stat & {
				#title:       "Memory"
				#description: "Of all the nodes together."
				#query:       "1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes)"
				#unit:        "percent-decimal"
				#steps: [{value: 0.8, color: #warn}, {value: 0.9, color: #bad}]
			},
			#Stat & {
				#title:       "Databases down"
				#description: "Instances of the platform's own Postgres databases that do not answer."
				#query:       "count(cnpg_collector_up == 0) or vector(0)"
				#steps: [{value: 1, color: #bad}]
			},
		]
	}, {
		title:  "What needs a look"
		cols:   2
		height: 9
		panels: [
			#Table & {
				#title:       "Alerts"
				#description: "Every warning and critical alert that waits or fires."
				#queries: [#Now & {#query: #"max by (alertname, severity, alertstate, namespace) (ALERTS{severity=~"warning|critical"})"#}]
				#columns: [
					{name: "alertname", header: "Alert"},
					{name: "namespace", header: "Namespace"},
					{name: "severity", header: "Severity", width: 110},
					{name: "alertstate", header: "State", width: 110},
				]
			},
			#Table & {
				#title:       "Restarts in the last 24 hours"
				#description: "The containers that restarted the most."
				#queries: [#Now & {#query: "topk(15, sum by (namespace, pod, container) (increase(kube_pod_container_status_restarts_total[24h])) > 0.5)"}]
				#columns: [
					{name: "namespace", header: "Namespace"},
					{name: "pod", header: "Pod"},
					{name: "container", header: "Container"},
					{name: "value", header: "Restarts", format: {unit: "decimal", decimalPlaces: 0}, align: "right", sort: "desc", width: 110},
				]
			},
		]
	}, {
		title: "Nodes"
		cols:  3
		panels: [
			#Chart & {
				#title:       "CPU by node"
				#legendAt:    "bottom"
				#description: "How much of each node's CPU is used."
				#queries: [#Metric & {
					#query:  #"1 - avg by (nodename) (rate(node_cpu_seconds_total{mode="idle"}[$__rate_interval]) * on (namespace, pod) group_left (nodename) node_uname_info)"#
					#legend: "{{nodename}}"
				}]
				#unit:     "percent-decimal"
				#decimals: 0
				#max:      1
			},
			#Chart & {
				#title:       "Memory by node"
				#legendAt:    "bottom"
				#description: "How much of each node's memory is used."
				#queries: [#Metric & {
					#query:  "max by (nodename) ((1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes) * on (namespace, pod) group_left (nodename) node_uname_info)"
					#legend: "{{nodename}}"
				}]
				#unit:     "percent-decimal"
				#decimals: 0
				#max:      1
			},
			#Chart & {
				#title:       "Disk by node"
				#legendAt:    "bottom"
				#description: "How full the disk is that holds images, logs and local volumes."
				#queries: [#Metric & {
					#query:  #"max by (nodename) ((1 - node_filesystem_avail_bytes{mountpoint="/var"} / node_filesystem_size_bytes{mountpoint="/var"}) * on (namespace, pod) group_left (nodename) node_uname_info)"#
					#legend: "{{nodename}}"
				}]
				#unit:     "percent-decimal"
				#decimals: 0
				#max:      1
			},
		]
	}, {
		title: "Kubernetes API"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Requests each second by answer"
				#description: "The answers of the API server, by the class of their code."
				#queries: [#Metric & {
					#query:  #"sum by (class) (label_replace(rate(apiserver_request_total[$__rate_interval]), "class", "${1}xx", "code", "([0-9]).*"))"#
					#legend: "{{class}}"
				}]
			},
			#Chart & {
				#title:       "Slowest 1% of requests"
				#description: "By verb, without the requests that stay open."
				#queries: [#Metric & {
					#query:  "histogram_quantile(0.99, sum by (le, verb) (rate(apiserver_request_sli_duration_seconds_bucket{verb!~\"CONNECT|WATCH\"}[$__rate_interval]))) >= 0"
					#legend: "{{verb}}"
				}]
				#unit:     "seconds"
				#decimals: 3
			},
		]
	}, {
		title: "Projects and namespaces"
		cols:  2
		panels: [
			#Chart & {
				#title:       "CPU by namespace"
				#description: "In cores, of the ten namespaces that use the most."
				#queries: [#Metric & {
					#query:  #"topk(10, sum by (namespace) (rate(container_cpu_usage_seconds_total{container!=""}[$__rate_interval])))"#
					#legend: "{{namespace}}"
				}]
			},
			#Chart & {
				#title:       "Memory by namespace"
				#description: "Of the ten namespaces that use the most."
				#queries: [#Metric & {
					#query:  #"topk(10, sum by (namespace) (container_memory_working_set_bytes{container!=""}))"#
					#legend: "{{namespace}}"
				}]
				#unit:     "bytes"
				#decimals: 1
			},
			#Table & {
				#title:       "Projects close to a limit"
				#description: "The limits that are used the most."
				#queries: [#Now & {
					#query: #"topk(20, max by (namespace, resource) (kube_resourcequota{type="used"}) / (max by (namespace, resource) (kube_resourcequota{type="hard"}) > 0))"#
				}]
				#columns: [
					{name: "namespace", header: "Project"},
					{name: "resource", header: "Limit"},
					{name: "value", header: "Used", format: {unit: "percent-decimal", decimalPlaces: 0}, align: "right", sort: "desc", width: 110},
				]
			},
			#Table & {
				#title:       "Fullest volumes"
				#description: "Of the volumes that a pod mounts."
				#queries: [#Now & {
					#query: "topk(20, max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_used_bytes / kubelet_volume_stats_capacity_bytes))"
				}]
				#columns: [
					{name: "namespace", header: "Namespace"},
					{name: "persistentvolumeclaim", header: "Volume"},
					{name: "value", header: "Full", format: {unit: "percent-decimal", decimalPlaces: 0}, align: "right", sort: "desc", width: 110},
				]
			},
		]
	}, {
		title: "Agent Substrate"
		cols:  2
		panels: [
			#Chart & {
				#title:       "Workers"
				#description: "The workers of each pool that are ready."
				#queries: [#Metric & {
					#query:  "max by (ate_workerpool_namespace, ate_workerpool_name) (ate_workerpool_ready_workers)"
					#legend: "{{ate_workerpool_namespace}}/{{ate_workerpool_name}}"
				}]
				#decimals: 0
			},
			#Chart & {
				#title:       "Room for apps"
				#description: "How much of each pool's room for awake apps is taken."
				#queries: [#Metric & {
					#query:  "sum by (ate_workerpool_namespace, ate_workerpool_name) (ate_worker_actor_allocated) / (sum by (ate_workerpool_namespace, ate_workerpool_name) (ate_worker_actor_capacity) > 0)"
					#legend: "{{ate_workerpool_namespace}}/{{ate_workerpool_name}}"
				}]
				#unit:     "percent-decimal"
				#decimals: 0
				#max:      1
			},
		]
	}]
}
