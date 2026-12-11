---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Durable workflows
group: platform
weight: 20
outcome: Teams run long-lived workflows that survive restarts, with each team's namespace and workers kept apart.
planned: false
components:
  - temporal
  - temporal-worker-controller-crds
  - temporal-worker-controller
projects:
  - name: Temporal
    url: https://temporal.io/
  - name: Temporal Worker Controller
    url: https://github.com/temporalio/temporal-worker-controller
vendors:
  - name: Temporal Technologies
    offer: Temporal Cloud
    project: Temporal
    url: https://temporal.io/cloud
---

## What it does

Teams run durable workflows: each one continues after a restart or a
failure. Each team's workflows live in a Temporal namespace of its own, and each
team's workers are rolled out by version. A person reads and changes
workflows only in the namespaces their groups allow. Any member can list the
names and settings of every namespace, but not their workflows.

## How Holos delivers it

Holos renders the Temporal server, its database, and the Temporal Worker
Controller. A project opts in with one line in its CUE file. `cue vet`
refuses the opt-in on a cluster without Temporal.

Keycloak issues every token Temporal accepts. Temporal checks each token's
signature and audience, and reads from it the namespaces the person may use
and their role in each. The worker controller rolls out a new version of a
team's workers, moves work to it, and removes the old version once its
workflows finish.

A change to a project's access, or a new Temporal release, is one commit that
Argo CD syncs to each cluster only when a trusted key signed it.

## Evidence

What an auditor can read today:

- Which projects use Temporal, and their owners, editors and viewers, in
  git, with the history of every change.
- Temporal's record of each workflow's history in its database.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
