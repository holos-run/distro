---
# Generated from holos/foundation by go generate ./... (cmd/foundation-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: foundation
title: Monitoring
group: monitor
weight: 10
outcome: Holos offers a robust configuration layer that lets your existing SRE, platform and product teams add the dashboards and alerts they need most.
planned: false
components:
  - prometheus-operator-crds
  - kube-prometheus-stack
  - victoria-logs
  - opentelemetry-collector
  - telemetry-reader
  - opentelemetry-gateway
  - prometheus-projects
  - perses-operator
  - perses
projects:
  - name: Prometheus
    url: https://prometheus.io/
  - name: Prometheus Operator
    url: https://prometheus-operator.dev/
  - name: kube-prometheus-stack
    url: https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack
  - name: OpenTelemetry Collector
    url: https://opentelemetry.io/docs/collector/
  - name: VictoriaLogs
    url: https://docs.victoriametrics.com/victorialogs/
  - name: Perses
    url: https://perses.dev/
vendors: []
---

## What it does

The platform team learns of a problem on a cluster from an alert. The platform
collects the metrics of the nodes, of Kubernetes and of its own components,
keeps them for 15 days unless the cluster says otherwise, and compares them
with a set of rules that the Prometheus community maintains: a node that is
down, a workload that restarts again and again, a volume that is almost full.
An alert goes to the Slack channel or the email address that the cluster names.
With neither, it is listed in Alertmanager, and nobody is told.

This part is for the platform team, and it is on where a cluster asks for it.
One cluster of the maintainer runs it today.
What is planned and does not work yet: keeping traces.

The platform also keeps the log of every container and of every app for 30 days,
unless the cluster says otherwise. An app that sleeps when nobody uses it, and
moves to another machine when it wakes, leaves its log behind in one place. Each
line is marked with the project and the app that wrote it, and an app cannot
mark a line as another project's.

A project's owners and editors read the logs of their own project with one
`kubectl` command, also those of an app that no longer runs. Kubernetes decides
who may, by their role in the project, and nobody sees another project's lines.

An app can also send metrics and traces of its own to one address in the cluster.
The app proves who it is with a token that the cluster signed for it, and the
platform writes the project's name on each record from that token, so no app can
send as another project. The platform keeps the metrics for 15 days, unless the
cluster says otherwise. It counts the traces and does not keep them yet.

A project's metrics are in a Prometheus of their own, apart from the platform's.
A project can ask for the metrics of its own pods with the Prometheus
Operator's `ServiceMonitor` and `PodMonitor`, and for rules with a
`PrometheusRule`. It also finds there what the platform measures of its apps: their
memory and CPU, their restarts and crashes, their requests, and what they use of a
model. Each project reads its own metrics alone, with the same `kubectl` command as
its logs.

Each project also has dashboards in the browser, with nothing to set up. One shows an
app: its requests, its memory and CPU, its use of a model and its logs. Another shows the
whole project, with its limits and its alerts. Everyone in the project may open them,
also a viewer, who has no other way to the metrics. The logs stay for owners and
editors. A team adds dashboards of its own as objects in Kubernetes, from Git if it
likes. The platform team has a dashboard of the cluster.

Every project has alerts from the start, for an app that crashes or cannot start, and adds
its own as rules. The team says who hears of them with an `AlertmanagerConfig` of the Prometheus
Operator: a web address, a Slack channel, PagerDuty or email. The platform team decides which
hosts an alert may go to. Until it lists one, no project's alert leaves the cluster, and
the team sees its alerts on the dashboard.

## How Holos delivers it

Holos renders the Prometheus Operator, one Prometheus, one Alertmanager, and
the exporters that read the nodes and the objects of Kubernetes. A cluster turns
them on by name, and one block of its CUE file says how long metrics are kept,
the size of each volume, the memory, and where the alerts go. The key of the
Slack channel or of the mail server is a platform secret, and never in git.

The rules watch the pods and the volumes of every component of the platform.
Keycloak, the platform's databases, External Secrets, Agent Substrate, and the
Secrets Manager from its version 0.22.0, also give Prometheus metrics of their
own; the other components do not yet. Prometheus reads the monitors and the rules of the platform's
namespaces alone, so a project's people cannot change what the platform
watches.

A second Prometheus, which the same operator runs, reads the monitors and the rules
of the projects' namespaces. The operator writes the project's name on every metric
of a monitor and into every rule, after all that the monitor says. The API server
refuses a monitor that would read another project's pods or send the reader through a
proxy.

The alerts of the projects go to an Alertmanager of their own, which an operator of its own
runs. Prometheus writes the project's name over what a rule says, and an alert goes to the
receivers of that project alone. The network lets this Alertmanager connect to the hosts of
the platform team's list and to nothing else. The operator can read one Secret of a project,
by its name, for the keys of its receivers.

The OpenTelemetry Collector on every node reads the logs and sends them,
encrypted, to VictoriaLogs, one server with one volume. The logs hold whatever an
application prints, so an application that prints a password puts it there.

Prometheus, Alertmanager and VictoriaLogs have no sign-in of their own, so no
address leads to them. A platform engineer reaches them through the Kubernetes API, with the
rights that Kubernetes gives them. A project's people reach their own logs through
an API of the cluster: Kubernetes checks the person's role, and a small program
then adds the project's name to each query, which nothing in the query can take
away. That program is not in this distribution yet: its image is private.

A second collector, apart from the one for the logs, takes the metrics and the
traces of the projects' apps. It refuses a request without a token that was signed
for it alone, deletes every field in which a sender names a project or an app, and
then writes both from the token.
It sends the metrics to the Prometheus of the projects, and no other program does.

The dashboards are Perses, which people sign in to with the platform's own account. Perses
holds no data and no right of its own. It passes each person's identity on to the program
that answers `kubectl`, which asks Kubernetes and then adds the project's name to
the query. So a person sees in the browser what they may read with a command, and
nothing more. The platform makes the data sources, and a dashboard that brings one of its
own is refused. The three dashboards are written in CUE with Perses' own library.

## Evidence

What an auditor can read today:

- What is watched, and each alert's rule, in git, with the history of every
  change.
- The metrics of the last 15 days in Prometheus, and the alerts that fire now
  in Alertmanager.
- The metrics of the projects of the last 15 days, in a Prometheus of their own.
- The logs of the last 30 days in VictoriaLogs. They are for finding a fault, and
  are not the audit trail.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](controls-and-evidence.md).
