---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Monitoring
group: monitor
weight: 10
outcome: Holos offers a robust configuration layer that lets your existing SRE, platform and product teams add the dashboards and alerts they need most.
planned: false
components:
  - prometheus-operator-crds
  - kube-prometheus-stack
projects:
  - name: Prometheus
    url: https://prometheus.io/
  - name: Prometheus Operator
    url: https://prometheus-operator.dev/
  - name: kube-prometheus-stack
    url: https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack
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
What is planned and does not work yet: dashboards, logs and traces, and the
metrics and the alerts of a project's own applications.

## How Holos delivers it

Holos renders the Prometheus Operator, one Prometheus, one Alertmanager, and
the exporters that read the nodes and the objects of Kubernetes. A cluster turns
them on by name, and one block of its CUE file says how long metrics are kept,
the size of each volume, the memory, and where the alerts go. The key of the
Slack channel or of the mail server is a platform secret, and never in git.

The rules watch the pods and the volumes of every component of the platform.
Keycloak, the platform's databases, External Secrets, the Secrets Manager and
Agent Substrate also give Prometheus metrics of their own; the other components
do not yet. Prometheus reads the monitors and the rules of the platform's
namespaces alone, so a project's people cannot change what the platform
watches.

Prometheus and Alertmanager have no sign-in of their own, so no address leads to
them. A platform engineer reaches them through the Kubernetes API, with the
rights that Kubernetes gives them.

## Evidence

What an auditor can read today:

- What is watched, and each alert's rule, in git, with the history of every
  change.
- The metrics of the last 15 days in Prometheus, and the alerts that fire now
  in Alertmanager.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](controls-and-evidence.md).
