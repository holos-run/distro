---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Secrets
group: secure
weight: 30
outcome: Platform secrets are made in one place and copied to the workloads that need them, never written to git.
planned: false
components:
  - external-secrets
  - management-namespaces
  - secrets-manager
projects:
  - name: External Secrets Operator
    url: https://external-secrets.io/
  - name: Holos Secrets Manager
    url: https://github.com/holos-run/secrets-manager
vendors: []
---

## What it does

Platform secrets, such as passwords and keys, are made in one place and
copied only to the namespaces that need them. No secret is written to git.
Secrets the platform can make for itself, such as a database password, are
generated inside the cluster.

## How Holos delivers it

Holos renders the Secrets Manager, the External Secrets Operator and the
management namespaces. A person signs in to the Secrets Manager through
Keycloak and makes a secret in a management namespace. Only the platform
owners' group may create an organization. An `ExternalSecret` in the
namespace that needs the secret then copies it there, through that
namespace's own store.

The Secrets Manager may read and write secrets only in the project
namespaces that git renders. A password the platform generates is made once
in the cluster by the External Secrets Operator, and nothing of it is in git.

A change to which secret goes where is one commit that Argo CD syncs to each cluster
only when a trusted key signed it.

## Evidence

What an auditor can read today:

- The `ExternalSecret` objects in git: which secret is copied into which
  namespace, with the history of every change.
- The Secrets Manager's access rules in git: the namespaces it may write
  secrets in, and the group that may create an organization.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
