---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Dashboards of a project

This page is for the people of a project, on a cluster with `perses`. It says which
dashboards the project has, who sees what, and how to add one. The dashboards are
[Perses](https://perses.dev/), and its documentation applies, with the limits below. How it
is built is in `holos/README.md`, The dashboards of the projects.

## Open them

Open `https://perses.<cluster's domain>/` and sign in with the account of the platform.
The start page of the cluster has the link. You see the projects that you are a member of.

| Dashboard | What it shows |
| --- | --- |
| **App** | One app, which you pick at the top: its requests and errors, how long a request waited for the app, its CPU and memory, its restarts and crashes, what it used of a model, and its logs |
| **Project** | All apps of the project: their requests, CPU and memory, their pods that do not run, the project's limits and volumes, and its alerts |

**Explore**, in the menu, asks a question of your own in PromQL or LogsQL. Choose the project
first. Do not name the project in the query: the platform adds it.

## Who sees what

| Role | Metrics | Logs |
| --- | --- | --- |
| Owner, editor | Yes | Yes |
| Viewer | Yes | No. A panel with logs shows an error, and says so in its description |

A person who gets a role sees the project at the next sign-in. One who loses the role
in Kubernetes sees no data from then on. The change of a group in Keycloak counts when their
token is renewed, within minutes.

## Add a dashboard

A dashboard is an object in the project's namespace. Nobody changes one on the page, so what
you see is what is in Kubernetes, or in the project's repository
([Keep a project's resources in git](project-git.md)). This example is whole:

```yaml
apiVersion: perses.dev/v1alpha2
kind: PersesDashboard
metadata:
  name: memory
spec:
  config:
    display: {name: Memory}
    duration: 6h
    panels:
      memory:
        kind: Panel
        spec:
          display: {name: Memory of each pod}
          plugin:
            kind: TimeSeriesChart
            spec:
              yAxis: {format: {unit: bytes}}
          queries:
            - kind: TimeSeriesQuery
              spec:
                plugin:
                  kind: PrometheusTimeSeriesQuery
                  spec:
                    query: sum by (pod) (container_memory_working_set_bytes)
    layouts:
      - kind: Grid
        spec:
          display: {title: Memory}
          items:
            - {x: 0, y: 0, width: 24, height: 8, content: {$ref: "#/spec/panels/memory"}}
```

It is on the page a few seconds later. To see why one is not:

```sh
kubectl -n <project> describe persesdashboards memory
```

To start from one of the platform's:

```sh
kubectl -n <project> get persesdashboards app -o yaml
```

Or press **Edit** on a dashboard and try a change. Nothing is saved. Press **{ }** then, and put
the JSON under `spec.config` of an object of yours.

Give the copy another name. The platform writes `app` and `project` again when they
differ from its own.

- **Data sources.** Each project has two, and each is the default of its kind, so a query
  names none: `metrics` (`PrometheusDatasource`) and `logs` (`VictoriaLogsDatasource`). A
  project cannot write a data source, and a dashboard with `datasources` in its `config` is
  refused.
- **Limits.** A dashboard has at most 60 panels with 10 queries in each, 20 variables and
  30 groups of panels. The number of dashboards is in the project's quota
  (`kubectl describe resourcequota -n <project>`).
- **Traces** are not kept yet, so no panel shows one.
