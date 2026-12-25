package holos

import "strings"

// TelemetryReader is how a project reads its own telemetry on a cluster that names
// telemetry-reader (the See_What_Runs planning project,
// the-reader-kubernetes-decides-who-reads-what). The stores (Monitoring,
// components/monitoring.cue) answer whoever reaches them with every project's
// data. The reader, a program of holos-run/capabilities, is the one way for a
// project to reach them: Kubernetes decides who reads what, and the reader adds
// the project's filter to each query.
//
//   - It serves an API of the cluster, the group telemetry.holos.run, so a person
//     reads with kubectl, and the API server checks their right first: the verb
//     get on metrics/query, logs/query or traces/query in the project's
//     namespace. An owner and an editor read all three, and a viewer the metrics.
//   - Each project role's group is bound to one of the two ClusterRoles (roles)
//     by a RoleBinding (bindings) in the namespace of each ProjectClaim
//     (components/project) and each ProjectRoot (components/console-project-root),
//     which a release cuts (ProjectRoot.cut). No role aggregates into Kubernetes'
//     own, so a viewer still has nothing there.
//   - The Capability telemetry (capability, clusters.cue) says which projects have
//     it, and holds the commands.
//   - It also keeps the public keys of the two issuers of the workloads' tokens in
//     a ConfigMap beside the collector (keys), so that the collector can prove
//     who sends it telemetry while an issuer is down.
TelemetryReader: {
	enabled: Takes["telemetry-reader"]

	name:      "telemetry-reader"
	namespace: "telemetry-reader"
	labels: "app.kubernetes.io/name": name

	// group is the API group, and version its one version.
	group:   "telemetry.holos.run"
	version: "v1alpha1"

	// certificate is what it serves, by the Service's names, from the private CA
	// (PrivateCA.requesters).
	certificate: name
	host:        "\(name).\(namespace).svc"
	dnsNames: [host, "\(host).\(Cluster.network.dnsDomain)"]

	// ports are its doors, whose names are the Service's too: kube, for the API
	// server alone, by its client certificate, and those of its health and of its
	// own metrics. On a cluster with dashboards (Perses, components/perses.cue) it has
	// two more, for Perses alone: query, which answers a query with the token of the
	// person who is signed in, and review, which answers what Perses asks Kubernetes
	// of that person. The reader checks the token itself, since the API server knows
	// no person's token, and then asks the API server what the person may do.
	ports: {
		kube:    8443
		health:  8081
		metrics: 9090
		if Perses.enabled {
			query:  8444
			review: 8445
		}
	}

	// doors are the addresses of the last two.
	doors: {for D in ["query", "review"] {(D): "https://\(host):\(ports[D])"}}

	// review is the audience of the token that Perses shows at the door review.
	review: audience: name

	// image is from the capabilities' private repository of the cluster's Quay
	// (Capabilities.registry), and pullSecret what reads it.
	pullSecret: Capabilities.registry.pullSecret
	if Cluster.pins.telemetryReader != _|_ {
		let P = Cluster.pins.telemetryReader
		image: "\(Quay.host)/\(Capabilities.registry.org)/\(Capabilities.registry.repositories.reader):\(P.version)@\(P.digest)"
	}

	// stores are those that hold projects' telemetry, by signal: the address, and
	// how long it is kept, for a person. A signal that is not here is answered
	// with 501.
	stores: [("metrics" | "logs" | "traces")]: {url: string, kept: string}
	if Monitoring.logs.enabled {
		stores: logs: {
			url:  "https://\(Monitoring.logs.store.host):\(Monitoring.logs.store.port)"
			kept: "\(Cluster.monitoring.logs.retentionDays) days"
		}
	}

	if Monitoring.projects.enabled {
		stores: metrics: {
			url:  "https://\(Monitoring.projects.host):\(Monitoring.projects.port)"
			kept: "\(Cluster.monitoring.projects.retentionDays) days"
		}
	}

	// keys is the ConfigMap of the public keys, beside the collector. The render
	// has it with no data, which the reader writes.
	keys: {
		name:      "token-keys"
		namespace: Monitoring.logs.collector.namespace
		files: {
			kubernetes: "k8s.json"
			actors:     "ate.json"
		}
	}

	// roles are the ClusterRoles, by what they read, and roleOf the one that each
	// project role has.
	roles: {
		member: {name: "telemetry-member", signals: ["logs", "metrics", "traces"]}
		viewer: {name: "telemetry-viewer", signals: ["metrics"]}
	}

	// dashboards are the kinds that each of the two roles may get, which is what
	// Perses asks before it shows a project's dashboards or asks its data sources.
	dashboards: [if Perses.enabled for _, R in Perses.kinds {R}]
	roleOf: {
		owner:  roles.member.name
		editor: roles.member.name
		viewer: roles.viewer.name
	}

	// bindings are the RoleBindings of a project's groups, by project role, whose
	// name has the project's in place of %s.
	bindings: {
		for ROLE in #ProjectRoles {
			(ROLE): {
				name:        "%s-\(ROLE)s-telemetry"
				clusterRole: roleOf[ROLE]
			}
		}
	}

	// capability is the Capability's name, and spec what it says on a cluster
	// that offers it (HolosAPI.capabilities), unless the cluster says its own.
	capability: "telemetry"
	spec: {
		let Description = [
			if Perses.enabled {"See the dashboards of a project's own apps and make your own, read the logs and the metrics with kubectl, and have an app's own metrics collected. The traces come later."},
			if stores.metrics != _|_ {"Read the logs and the metrics of a project's own apps with kubectl, and have an app's own metrics collected. The traces come later."},
			"Read the logs of a project's own apps with kubectl, also of one that no longer runs. The metrics and the traces come later.",
		][0]
		displayName: *"Telemetry" | string
		description: *Description | string
		category:    *"operations" | string
		// What a project may write is admitted by the rules of
		// components/prometheus-projects.
		if stores.metrics != _|_ {
			resources: [
				for R in Monitoring.projects.kinds {group: Monitoring.projects.group, resource: R},
				if Perses.enabled {group: Perses.group, resource: Perses.kinds.PersesDashboard},
			]
		}
		instructions: *"""
			---
			name: \(capability)
			description: "\(Description)"
			---

			# Telemetry

			Read what the project's apps wrote with one `kubectl` command for each question. The project's owners and editors read its logs, metrics and traces, and its viewers read its metrics, in the platform's pages alone.
			\([if Perses.enabled {Commands.dashboards}, ""][0])
			\(strings.Join([for S in ["logs", "metrics", "traces"] {[if stores[S] != _|_ {strings.Replace(Commands[S], "KEPT", stores[S].kept, -1)}, "This cluster keeps no \(S) of projects yet."][0]}], "\n\n"))

			## What each answer means

			| Answer | Meaning | What to do |
			| --- | --- | --- |
			| Lines | They are the project's own, and no other project's. | |
			| Nothing, with a `Warning` | The query worked and found nothing. The warning names the project, the time searched and how long the data is kept. Nothing from before the project was claimed is shown. | Search a longer time, or check the app's name. |
			| `Forbidden`, `cannot get resource` | Kubernetes says that this person may not read it. | Ask an owner of the project for the role editor. |
			| `Forbidden`, `cannot read its telemetry` | The cluster does not offer telemetry to this project. | Ask the platform team. |
			| `NotFound`, `no project` | The namespace is not a claimed project. | Check the name. |
			| `BadRequest` | The message says what is wrong with the query. | Correct the query. |
			| `NotImplemented` | The cluster keeps no such data yet. | It is no fault of the project. |
			| `TooManyRequests` | The project has \(queries) queries running. | Wait for one to end. |
			| `Timeout` | The query took too long. | Ask for less time, or narrow the query. |
			| `ServiceUnavailable`, `BadGateway` | A fault of the platform. | Try again, and then tell the platform team. |

			Never take an empty answer as a sign that the platform lost the data before you read the warning.
			""" | string
	}

	// queries is how many queries of one project run at once.
	queries: 5

	let Path = "/apis/\(group)/\(version)/namespaces/my-project"
	let Commands = {
		dashboards: """

			## Dashboards

			A person sees the project at \(Perses.url)/projects/my-project, with the account that they sign in to the platform with. The platform gives each project two dashboards: `app`, for one app, and `project`, for all of it. Explore, on the same page, runs a query.

			A dashboard of the project's own is a `PersesDashboard`:

			```yaml
			apiVersion: \(Perses.group)/\(Perses.version)
			kind: PersesDashboard
			metadata: {name: web, namespace: my-project}
			spec:
			  config:
			    display: {name: Web}
			    duration: 6h
			    panels:
			      memory:
			        kind: Panel
			        spec:
			          display: {name: Memory}
			          plugin: {kind: TimeSeriesChart, spec: {}}
			          queries:
			            - kind: TimeSeriesQuery
			              spec:
			                plugin:
			                  kind: PrometheusTimeSeriesQuery
			                  spec: {query: "sum by (pod) (container_memory_working_set_bytes)"}
			    layouts:
			      - kind: Grid
			        spec:
			          items:
			            - {x: 0, y: 0, width: 12, height: 8, content: {$ref: "#/spec/panels/memory"}}
			```

			- Copy from one that works: `kubectl get persesdashboard app -o yaml`. The platform writes `app` and `project` again when somebody changes them, so give a copy another name.
			- A dashboard cannot be changed on the page. Write the object, with kubectl or in Git.
			- Name no data source. The project has one for its metrics and one for its logs, and each panel finds it. A dashboard with a data source of its own is refused.
			- A panel of logs has the plugin `LogsTable` and the query `VictoriaLogsLogQuery`. A viewer of the project sees an error in it, since only owners and editors read logs.
			- It shows some seconds after it is written. `kubectl describe persesdashboard web` says why one does not.

			"""
		logs:    """
			## Logs

			The last 200 lines of the app `web`, of the last hour, in order:

			```bash
			kubectl get --raw "\(Path)/logs/default/query/select/logsql/query?start=1h&query=%22resource.attribute.service.name%22%3A%3Dweb%20%7C%20sort%20by%20(_time)%20desc%20limit%20200%20%7C%20sort%20by%20(_time)%20%7C%20fields%20_time%2C%20_msg"
			```

			- The query is [LogsQL](https://docs.victoriametrics.com/victorialogs/logsql/). Encode it for a URL: a space is `%20`, `"` is `%22`, `|` is `%7C`, `:` is `%3A`, `=` is `%3D`. The one above is `"resource.attribute.service.name":=web | sort by (_time) desc limit 200 | sort by (_time) | fields _time, _msg`.
			- Do not filter on the project. The platform does it, and no query can take the filter away.
			- `start` and `end` take an age, such as `30m` or `2d`, or a time, such as `2027-01-31T08:00:00Z`. The logs are kept for KEPT.
			- An app is a `Workload`'s name, an agent's, or the name that a pod's labels give it. List the apps with `select/logsql/field_values?query=*&start=1d&field=resource.attribute.service.name` in place of what follows `query/`.
			- Find a word in any case with `query=i(error)`. `query=error` finds it in lower case alone. Where the app writes its level in JSON, `query=severity_text%3AERROR` finds those lines, always in capitals.
			- An answer has 1000 lines at most, one JSON object each, and does not say when it leaves some out. Set `limit`, up to 10000, for more. A query that sorts by time alone loses the newest lines first, so take the newest as the command above does.
			- A line is there some seconds after the app wrote it, also when the app sleeps or is gone.
			- An app can print a password or a person's data. Do not copy a line to a place where others can read it.
			"""
		metrics: """
			## Metrics

			The memory of each container of the project now:

			```bash
			kubectl get --raw "\(Path)/metrics/default/query/api/v1/query?query=container_memory_working_set_bytes"
			```

			- The query is [PromQL](https://prometheus.io/docs/prometheus/latest/querying/basics/), encoded for a URL. `api/v1/query_range` takes `start`, `end` and `step` too, and `api/v1/label/__name__/values` lists the names.
			- Do not filter on the project. The platform does it.
			- What the platform measures is there for every project: `container_*` and `kube_*` for its pods, `atenet_router_route_duration_seconds_*` and `ate_actor_*` for its apps on Agent Substrate, by `service_name`, and `agentgateway_*` for its use of models.
			- An app on Agent Substrate sends its own metrics with an OpenTelemetry library, which finds the address and needs no setup. A name gets `_` for each dot, and the unit and `_total` at its end.
			- An ordinary pod's own metrics are read when the project has a `ServiceMonitor` or a `PodMonitor` of the Prometheus Operator:

			```yaml
			apiVersion: monitoring.coreos.com/v1
			kind: PodMonitor
			metadata: {name: web, namespace: my-project}
			spec:
			  selector: {matchLabels: {app: web}}
			  podMetricsEndpoints:
			    - {port: metrics, path: /metrics, followRedirects: false}
			```

			- `port` is the name of the container's port. `followRedirects: false` is required. A refusal names a field that a project may not set. Ask for `up` after two minutes: 1 says that the pod answers.
			- A `PrometheusRule` records what is often asked, over the project's own metrics. Each group needs a `limit`, such as 100. It raises alerts too: ask for `ALERTS`, or look at the dashboard `project`.
			- An `AlertmanagerConfig` (`monitoring.coreos.com/v1alpha1`) says who is told of the project's alerts. Its messages go only to hosts that the platform team lists, and a refusal names those. A key belongs in the Secret `alert-receivers`, and no other Secret can be named.
			- `kubectl describe resourcequota` shows how many of each the project may have.
			- The metrics are kept for KEPT. Those from before the project was claimed can still show.
			"""
		traces:  """
			## Traces

			Up to 20 traces of the app `web` from the last hour:

			```bash
			kubectl get --raw "\(Path)/traces/default/query/api/traces?service=web&lookback=1h&limit=20"
			```

			- One trace is at `api/traces/<trace ID>`. It holds the project's own spans, and says nothing of another project's.
			- The traces are kept for KEPT.
			"""
	}
}
