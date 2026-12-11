---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Developer delivery
group: platform
weight: 10
outcome: A developer deploys an app and its previews with a stock command-line tool, inside the platform's guard rails.
planned: false
components:
  - machines-api
projects:
  - name: flyctl
    url: https://github.com/holos-run/flyctl
    note: The holos-run fork of the command-line tool, which talks to the platform's machines-api.
vendors: []
---

## What it does

A developer deploys an app with a familiar command-line tool, such as
`fly launch` and `fly deploy`, on the company's own platform. Every deploy is
held to limits the platform team writes down. People reach the app by their
role in its project, after they sign in.

## How Holos delivers it

Holos renders machines-api, a server that answers the holos-run build of the
fly command-line tool. A project opts in with one line in its CUE file, and
the project then is the app: the app has the project's name, namespace and
people. Its machines run in sandboxes, as agents do.

The platform team writes the limits in CUE: a machine's CPUs and memory, how
many machines an app may have, and the registry repository its image must
come from. machines-api refuses an image from anywhere else. On a cluster
that is not marked as production, it lets the size limits through and
records each breach as a finding on the release.

To open an app, a person signs in through Keycloak, and a proxy in front of
the app checks their role. Viewers may read, editors
and owners may change, and anyone else is refused with a request ID.

A change to the limits or to who may deploy is one commit that Argo CD syncs to each cluster
only when a trusted key signed it.

## Evidence

What an auditor can read today:

- The limits and each project's owners, editors and viewers, in git, with
  the history of every change.
- The findings machines-api records on a release that broke a limit.
- The log of the proxy in front of the apps, which records every refused
  request with its request ID.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
