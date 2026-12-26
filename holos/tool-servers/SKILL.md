---
name: tool-servers
description: Run a tool server (MCP) in a project with ToolHive, behind a proxy that checks who may call each tool. Use it when a person wants a tool server for the agents or the people of a project.
---

# Tool servers

A tool server is an `MCPServer` of ToolHive in the project's namespace. ToolHive runs a
proxy in front of it, which checks the token of each caller and the policy for each tool.
These are ToolHive's own kinds, so its documentation holds, within the limits below. The
platform puts what they need in the project within two minutes after an owner turns tool
servers on.

## Ask the person first

- The project, when more than one could be meant.
- The image, how it speaks MCP (`stdio`, or HTTP and the port), and the keys that it needs.
- Whether agents or people call it, and who may call which tool. Never permit a tool that
  nobody asked for.

## A server for the project's agents

Two objects of ToolHive: who may call what, and the server.

```yaml
apiVersion: toolhive.stacklok.dev/v1beta1
kind: MCPAuthzConfig
metadata:
  name: orders
  namespace: my-project
spec:
  type: cedarv1
  config:
    entities_json: "[]"
    policies:
      - |
        permit(principal, action == Action::"call_tool", resource)
        when {
          principal has claim_sub && principal.claim_sub like "actor/my-project/*" &&
          (resource == Tool::"echo" || resource == Tool::"get-sum")
        };
---
apiVersion: toolhive.stacklok.dev/v1beta1
kind: MCPServer
metadata:
  name: orders
  namespace: my-project
spec:
  image: ghcr.io/stacklok/dockyard/npx/server-everything:2026.8.31@sha256:cb2e2287d4b6a7d25affee2cde10265bfbf91f9dc38d5cbc8165c6b23fd0cded
  transport: streamable-http
  args: [streamableHttp]
  env:
    - {name: PORT, value: "3001"}
  mcpPort: 3001
  oidcConfigRef:
    name: agents
    audience: orders.my-project
  authzConfigRef:
    name: orders
  audit:
    enabled: true
  resources:
    requests: {cpu: 10m, memory: 64Mi}
    limits: {memory: 256Mi}
```

- The policies are in Cedar. The proxy refuses a call that no `permit` allows, and hides the
  tool from the caller. `forbid` wins over `permit`.
- `actor/my-project/*` is every agent of the project. Agents of other projects have
  another name there. Prompts and resources need a `permit` for the actions `get_prompt` and
  `read_resource`.
- `audience` is `<the name of the MCPServer>.<the project>`.

With the capability `agents`, tell the agents where it is, with the same audience:

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: RemoteMCPServer
metadata:
  name: orders
  namespace: my-project
spec:
  description: The orders of the shop
  url: http://mcp-orders-proxy.my-project.svc.cluster.local:8080/mcp
  actorJwt:
    audiences: [orders.my-project]
```

An `Agent` names it in `tools`, as the instructions of `agents` say. Its status says
`DiscoveryDisabled` and lists no tools, since only the agent has a token to ask for them. That
is no fault.

## A server for people

It differs in `oidcConfigRef` and in the policy. People reach it at an address of the
platform. Write one that you guess, and the refusal says the right `resourceUrl`:

```yaml
  oidcConfigRef:
    name: people
    audience: tool-servers-my-project
    resourceUrl: https://toolhive.<the cluster's domain>/projects/my-project/orders/mcp
    scopes: [openid, profile, email]
```

```yaml
    policies:
      - |
        permit(principal, action == Action::"call_tool", resource == Tool::"echo")
        when { principal has claim_email && principal.claim_email == "<the person's email>" };
```

The address works a minute after the server is ready. A person adds it to Claude Code, and
signs in in the browser:

```bash
claude mcp add --transport http --client-id tool-servers-my-project orders https://toolhive.<the cluster's domain>/projects/my-project/orders/mcp
```

Their computer has to reach the cluster's network and trust its certificates. When agents and
people both need the tools, write the server twice, under two names.

## Find and look at one

The label `provides.holos.run/mcp-server` is on each tool server that the project has. The
platform sets it, so leave it out of what you write.

```bash
kubectl -n my-project get mcpservers -l provides.holos.run/mcp-server
kubectl -n my-project get mcpserver orders -o yaml
kubectl -n my-project logs deploy/orders
kubectl -n my-project logs statefulset/orders
```

A new server is `Pending` for about a minute. `Ready` says that the proxy runs. The logs need
`kubectl`. The log of the `Deployment` is the proxy's: it has one line for each call, with the
caller and the outcome `success` or `denied`. The log of the `StatefulSet` is the tool server's
own.

## What a project may set

A refusal names each field and what to write. Tell the person what it says, and do not try
another project.

- `image`, `args`, `env`, `transport`, `mcpPort`, `resources`, `secrets`, `instructions`,
  `proxyMode`, `sessionAffinity`, `proxyReadTimeout` and `maxRequestBodySize`.
- `oidcConfigRef.name` is `agents` or `people`. `authzConfigRef` and `audit.enabled: true` are
  required.
- Not the pod template, a ServiceAccount, `volumes` or another field of `resourceOverrides`. Put files in the image.
- The name has at most 50 characters and does not end in `-proxy`.

**A key** goes in a Secret of the project, never in `env` or `args`, which every viewer reads:

```yaml
  secrets:
    - {name: orders-api, key: token, targetEnvName: ORDERS_API_TOKEN}
```

**A host outside the cluster** has to be open for the server. Ask an owner to approve it for the
`Pod` with the name of the `MCPServer`.

**An image that needs a password** gets it from a Secret of the type `kubernetes.io/dockerconfigjson`.
ToolHive gives it to the server's pod too:

```yaml
  resourceOverrides:
    proxyDeployment:
      imagePullSecrets: [{name: my-registry}]
```

**The image** runs as the user 1000 and can write no file, not even in `/tmp`. So one that downloads
its package at each start, with `npx` or `uvx`, does not work: use one with the package in it, such
as Stacklok's dockyard images.

## What to know

- Only the proxy can call the server's own port. Other pods of the project are refused.
- The proxy hands the caller's token on to the server. It is good for this project's servers alone.
- Each server is two pods. `kubectl -n my-project describe resourcequota` shows what is left.
- ToolHive's operator can read and change the Secrets, the roles and the workloads of a
  project that has tool servers turned on.
- No workload of yours may run as a ServiceAccount whose name ends in `-proxy-runner`.

## Delete one

Ask the person first. Its pods stop at once. Delete the `MCPAuthzConfig` after it.

```bash
kubectl -n my-project delete mcpserver orders
```

When an owner turns tool servers off, those that are there go on. Nobody can make or change
one until it is on again.
