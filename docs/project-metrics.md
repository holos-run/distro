---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Metrics of a project

This page is for a project's owners and editors, on a cluster with
`prometheus-projects`. It says which metrics the project has, how to add its own, and
how to read them. The kinds are the Prometheus Operator's own, so its
[documentation](https://prometheus-operator.dev/docs/developer/getting-started/) applies,
with the limits below. How it is built is in `holos/README.md`, The metrics of the projects.

## What is there without any work

| Metrics | What they say |
| --- | --- |
| `container_*`, `kube_*`, `kubelet_volume_stats_*` | The pods of the project: CPU, memory, restarts, volumes, and the project's quota |
| `atenet_router_route_duration_seconds_*` | The requests to each app on Agent Substrate, and how long each waited for the app to be reached. An app that sleeps wakes in that time. The time of the app's own answer is not in it |
| `postgres_backup_*` | How the backup of each PostgreSQL server of a production project stands: `last_full_copy_timestamp_seconds`, `log_archived` and `due_since_timestamp_seconds` |
| `ate_actor_crashes_total`, `ate_actor_stats_*` | The crashes, the CPU and the memory of each app on Agent Substrate, while it is awake |
| `agentgateway_*` | What each app used of a model |
| `alertmanager_notifications_total`, `alertmanager_notifications_failed_total` | The messages to each receiver of the [alerts](project-alerts.md), and those that failed |

`service_name` is the app, by the name that its logs have. The metrics are one minute apart.

## Read them

To see them as charts, open the project's [dashboards](project-dashboards.md). To ask with a command:

```sh
kubectl get --raw "/apis/telemetry.holos.run/v1alpha1/namespaces/<project>/metrics/default/query/api/v1/query?query=container_memory_working_set_bytes"
```

The query is PromQL, encoded for a URL. `api/v1/query_range`, `api/v1/series`,
`api/v1/labels` and `api/v1/label/<name>/values` work too. Do not name the project in the
query: the platform adds it, and no query can take it away. The capability
`telemetry` has more, with what each answer means.

## Add the metrics of a pod

The pod serves them in [Prometheus' format](https://prometheus.io/docs/instrumenting/exposition_formats/)
at a port that has a name. This example is whole:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: metrics-example
spec:
  selector: {matchLabels: {app: metrics-example}}
  template:
    metadata: {labels: {app: metrics-example}}
    spec:
      containers:
        - name: app
          image: quay.io/brancz/prometheus-example-app:v0.5.0
          ports: [{name: metrics, containerPort: 8080}]
          resources: {requests: {cpu: 10m, memory: 32Mi}, limits: {memory: 64Mi}}
---
apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: metrics-example
spec:
  selector: {matchLabels: {app: metrics-example}}
  podMetricsEndpoints:
    - port: metrics
      followRedirects: false
```

Two minutes later the query `up` has a series for the pod, and its value is 1.

| Field | What a project may set |
| --- | --- |
| `selector` | At most 10 `matchLabels` and 10 `matchExpressions`. They select in the project's own namespace |
| `jobLabel`, `podTargetLabels`, `targetLabels` | Keys of labels, at most 10 in a list |
| `endpoints[]`, `podMetricsEndpoints[]` | At most 3 |
| `port`, `targetPort`, `portNumber` | The name or the number of a port |
| `path`, `params`, `scheme` | A path of at most 500 characters, and at most 5 parameters |
| `followRedirects` | Required, and `false` |
| `interval`, `scrapeTimeout` | An interval from 30 seconds to one hour, and one minute unless set. A timeout up to 99 seconds, and not longer than the interval |
| `honorLabels`, `metricRelabelings` | At most 10 relabelings. The project's label is written after them |
| `sampleLimit` | At most 2000 for each target. A target with more gives nothing, and `up` is 0 |
| `targetLimit` | At most 10 for each endpoint. With more, none is read |
| `labelLimit`, `labelNameLengthLimit`, `labelValueLengthLimit` | At most 40, 200 and 1024 |
| `fallbackScrapeProtocol` | Any value, for an app that does not say which format it writes |
| `tlsConfig` | `serverName` and `insecureSkipVerify` |

Every other field is refused, and the refusal names it. `relabelings` and a proxy could
read another project's pod, and a reference to a Secret or a file would be read with
rights that are not the project's.

## Send them from an app

An app on Agent Substrate has no address to read, since it sleeps. It sends its metrics with
an OpenTelemetry library, which finds the address in its environment
([Workloads on Agent Substrate](project-capabilities.md#workloads-on-agent-substrate)).
An ordinary pod can do so too (`holos/README.md`, Sending metrics and traces).

- `http.server.duration` in seconds becomes `http_server_duration_seconds`, and a counter gets
  `_total`.
- `job` is `<project>/<app>`, also when the app sets a label `job`.
- `instance` is `service.instance.id`. A library that makes a new one at each start makes new
  series each time the app wakes.
- Do not put a user, a session or a URL with an ID in a label: each value is a new series.

## Rules

A `PrometheusRule` records a query or raises an alert, over the project's own metrics alone:

```yaml
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata:
  name: metrics-example
spec:
  groups:
    - name: metrics-example
      limit: 100
      rules:
        - alert: MetricsExampleDown
          expr: up{job=~".*/metrics-example"} == 0
          for: 5m
          annotations:
            summary: "{{ $labels.pod }} does not answer."
```

- An object holds at most 5 groups with 20 rules in each. A group runs each minute, or
  each 30 seconds at most.
- `limit` is required, and at most 1000. In a group with alerts, `limit` times the number of its alerts is at most 200. A rule that gives more series or alerts fails.
- A label or an annotation is a text of at most 1000 characters. Its template may write
  `$value` or `$labels.<name>`, and pass it through `printf` with one verb, `title`,
  `toUpper`, `toLower`, `stripPort`, `stripDomain` or a function that starts with
  `humanize`. All else, such as `if`, `range` and `query`, is refused.
- The dashboard of the project and the query `ALERTS` show the alerts that are pending or fire.
  [Alerts of a project](project-alerts.md) says how to be told of them.

## Limits

A project may have 5 of each of the three kinds, unless its limits were raised
(`kubectl describe resourcequota -n <project>`). All projects share one Prometheus. The platform
team stops the metrics of a project that sends so many that the others' would be lost.

The metrics are kept for 15 days, unless the cluster says otherwise. When a project is deleted,
what is kept of it stays until then.
