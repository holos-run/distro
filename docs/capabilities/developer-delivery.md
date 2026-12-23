---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Developer delivery
group: platform
weight: 10
outcome: A developer publishes a site or runs a stack in their own project, with one call, inside the platform's guard rails.
planned: false
components:
  - console-project-root
  - kro
projects:
  - name: kro
    url: https://kro.run/
vendors: []
---

## What it does

A developer publishes a static site, or runs an app with its databases, in
their own project on the company's own platform. They ask for it with one call
to the Holos API, from Claude or from a program. Every call is held to limits
the platform team writes down. People open the result by their role in its
project, after they sign in. Each pull request of a repository can have its own
running copy of the app, a preview, which goes when the pull request closes.

## How Holos delivers it

A project is one record. The platform makes its namespace, its groups and its
rights from that record, and removes them with it.

The Holos API is a server on each cluster. It is not in this distribution: a
site adds it as a component of its own. The platform team offers each
capability in CUE, such as static sites, and says which projects may use it. A
developer asks the API which capabilities their project can use, and the API
gives the reason when it refuses one.

A stack runs in a sandbox, as agents do. Its images come only from the
registries that the platform team allows. A static site is a set of files, and
the API holds the number of its files and their size.

For previews, the platform team connects a repository to a project. The platform
then makes a preview for each pull request from a recipe in that repository,
once the image of its commit is built.

To open a site, a stack or a preview, a person signs in through Keycloak, and the
platform checks their role in the project. Anyone else is refused.

A change to the limits or to who may use a capability is one commit that Argo CD
syncs to each cluster only when a trusted key signed it.

## Evidence

What an auditor can read today:

- The limits and the capabilities each cluster offers, in git, with the
  history of every change.
- The owners, editors and viewers of each project that is kept in git.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
