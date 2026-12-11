---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Agent and MCP control
group: control
weight: 10
outcome: Agents run in sandboxes, and the MCP tools they call sit behind a proxy that checks who is calling and what they may do. Holos incorporates the cross vendor Agent Substrate project for robust sandboxing.
planned: false
components:
  - toolhive-crds
  - toolhive-operator
  - toolhive
  - kagent-crds
  - kagent
  - substrate
  - substrate-shim
projects:
  - name: ToolHive
    url: https://github.com/stacklok/toolhive
  - name: kagent
    url: https://kagent.dev/
  - name: Agent Substrate
    url: https://ate.dev/
  - name: agentgateway
    url: https://agentgateway.dev/
    note: 'Bundled with istiod, not deployed: istiod ships its templates, and no Gateway uses them yet.'
vendors:
  - name: Stacklok
    offer: Stacklok platform
    project: ToolHive
    url: https://stacklok.com/platform/
  - name: Solo.io
    offer: Solo Enterprise for Agent Substrate and kagent
    project: kagent
    url: https://www.solo.io/products/kagent-enterprise
---

## What it does

Agents run in sandboxes, apart from the platform's other workloads. The
tools an agent or a person calls over MCP, the Model Context Protocol, sit
behind a proxy that checks who is calling and which tools that caller may
use. The rules are written in git, and the proxy logs each request with its
caller and outcome. Holos incorporates the cross vendor Agent Substrate
project to provide the robust sandboxing.

## How Holos delivers it

Holos renders Agent Substrate, which runs each agent as a sandboxed process,
and the gateway through which a person reaches an agent with a Keycloak
token. It also renders kagent and the ToolHive operator with one MCP server.
Each cluster names its kinds of sandbox: gVisor, which puts a kernel between
the agent and the host, by default, and on some clusters also a small
virtual machine with a kernel of its own. kagent writes, for each agent,
the network places it may connect to.

ToolHive's proxy accepts only a Keycloak token. A written policy decides
which tools each group may call: the platform owners may call every tool but
one that would reveal the server's settings, and anyone else is denied every
tool. The proxy lists only the tools the caller may call. Network policy lets
the MCP server talk only to its proxy, and lets it send nothing out.

agentgateway is bundled with istiod, not deployed: istiod carries its
templates, and no gateway uses them yet.

A change to a policy, an agent or a release is one commit that Argo CD syncs
to each cluster only when a trusted key signed it.

## Evidence

What an auditor can read today:

- The tool policy, the network policies and the agents' definitions, in
  git, with the history of every change.
- ToolHive's proxy log, which records each MCP request with its caller and
  its outcome, allowed or denied.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
