---
name: agents
description: Run an agent of a project's own on kagent, with a model, instructions, tools and skills, in the project's namespace. Use it when a person wants to make, change, talk to or delete an agent.
---

# Agents

An agent is an `Agent` in the project's namespace. It names a harness, which is the
program that runs it, and a template: its instructions, its model, its tools and its
skills. These are kagent's own kinds, so its documentation holds, within the limits
below. The platform puts the harnesses in the project within two minutes after an owner
turns agents on.

## Ask the person first

- The project, when more than one could be meant.
- What the agent is for, and which tools it needs.

## Look at what the project has

```bash
kubectl -n my-project get modelconfigs
kubectl -n my-project get egresspolicies
kubectl -n my-project get remotemcpservers -o yaml
kubectl -n my-project get harnesses -o custom-columns='NAME:.metadata.name,FORMATS:.metadata.annotations.harnesses\.holos\.run/model-formats,ASKS A PERSON:.metadata.annotations.harnesses\.holos\.run/approval,KEEPS TO A TOOL LIST:.metadata.annotations.harnesses\.holos\.run/tool-list,DEFAULT:.metadata.annotations.harnesses\.holos\.run/default'
```

**Choose the harness by what the agent needs.** Take the default when none of these decides:

- `FORMATS` has to name the format of the model: `anthropic` for a `ModelConfig` with the
  provider Anthropic.
- A tool with `requireApproval: true` needs a harness that asks a person.
- A tool with a list in `tools` needs one that keeps to a tool list.

On a harness that cannot do it, the agent does not become ready, and its status says so.
Kinds of harness (`kubectl get harness NAME -o yaml`, under `spec`) also differ in this:

| Kind | Good for | Ignores or refuses |
| --- | --- | --- |
| `kagent` | most agents, also with an answer in a fixed form (`outputSchema`) | nothing in a template |
| `claude` | work on files and code, with Claude Code | Ignores `stream: false` and a tool server's time limits. Refuses `outputSchema` and each setting of a `ModelConfig` but `cacheTTL: 5m` |
| `byo` | a program of a team's own | what its image does not read |

**The model.** With no `ModelConfig`, make this one with `kubectl`. It needs the capability
`model-access`, whose instructions say which models the project may use:

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: ModelConfig
metadata:
  name: my-model
  namespace: my-project
spec:
  provider: Anthropic
  model: claude-haiku-5-5
  anthropic:
    baseUrl: http://agentgateway.agentgateway.svc.cluster.local
  actorJwt:
    audiences:
      - agentgateway.agentgateway.svc.cluster.local
      - kagent-agent-info
```

## Make or change an agent

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: Agent
metadata:
  name: helper
  namespace: my-project
spec:
  harnessRef:
    name: kagent
  egressPolicyRefs:
    - name: telemetry
  template:
    inline:
      description: Answers questions about the project.
      modelConfig:
        name: my-model
      systemPrompt: |
        You help the people of this project. Answer in short, plain sentences.
```

The egress policy `telemetry` sends the agent's metrics and traces to the platform. If the
project has none, leave `egressPolicyRefs` out: an agent that names a policy which is not
there does not become ready.

For what several agents share, make an `AgentTemplate`, whose `spec` has the same fields
as `inline`, and write `template: {ref: {name: shared}}` instead of `inline`. To move an agent
to another harness, change `harnessRef.name`.

```bash
kubectl -n my-project wait agents.api.kagent.dev/helper --for=condition=Ready --timeout=5m
kubectl -n my-project get agents.api.kagent.dev helper -o yaml
```

When it is not ready, a condition in its status says why. The project's owners,
editors and viewers talk to it on kagent's page. A viewer can also approve a call that waits
for a person, in their own conversation.

## Tools

A `RemoteMCPServer` says where a tool server is. The capability `tool-servers` runs one in the
project, and its instructions have both objects. For a server outside the cluster:

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: RemoteMCPServer
metadata: {name: payments, namespace: my-project}
spec:
  description: The payments of the shop
  url: https://mcp.example.com/mcp
  headersFrom:
    - name: X-API-Key
      valueFrom: {type: Secret, name: payments-key, key: key}
```

`status.discoveredTools` has its tools, once it is `Accepted`. The agent names it in `tools`:

```yaml
      tools:
        - mcp:
            server: {kind: RemoteMCPServer, name: payments}
            tools: [refund]
            requireApproval: true
```

- With no list in `tools`, the agent gets every tool of the server. Do not drop a list or
  an approval to make an agent start without asking the person.
- Do not bind one address twice, once with `requireApproval` and once without: the agent
  does not become ready. One server can be bound twice when each binding lists other tools,
  such as `[list]` without an approval and `[refund]` with one.
- **A list and an approval do not hold for commands that the agent runs in its shell.** A tool
  that it must never use has to be refused by the server.
- `subAgent` gives another `AgentTemplate` of the project as a tool.

## What a project may set

A refusal names each field, its limit and whom to ask. Tell the person what it says, and do
not try another project.

- In a template: `description`, `modelConfig`, `systemPrompt`, `outputSchema`, `tools`,
  `skills` and `plugins`. At most 32768 characters of `systemPrompt`, 1024 of a
  `description` and 20 `tools`, unless the platform team set others.
- No text from a ConfigMap: not `systemPromptFrom`, `outputSchemaFrom` or `promptTemplate`.
- A skill or a plugin comes from a `git` repository with a full `commit`, or from an `oci`
  image with its digest, and only from the owners that the refusal names. An owner of the
  project may also have to approve the host.
- `ModelProviderConfig` and `SandboxTemplate` are the platform's. Write a `ModelConfig`, or a
  `Workload`.
- Every reference is to an object of the same project.
- `url` of a `RemoteMCPServer` is a Service of the project,
  `http://NAME.my-project.svc.cluster.local:PORT/PATH`, or `https://` and a host outside the
  cluster, which an owner may have to approve. `actorJwt.audiences` end in `.my-project`.
  `tokenPassthrough` is refused.

**A harness of the project's own** has the kind `byo`: an image that speaks kagent's
runtime contract, by digest, from a registry that a `Workload` may use.

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: Harness
metadata:
  name: my-harness
  namespace: my-project
spec:
  byo: {}
  workload:
    image: ghcr.io/my-team/my-harness@sha256:<digest>
    command: ["/my-harness"]
  substrate:
    workerPoolRef: {name: agents}
    snapshotPolicy: {location: s3://substrate/my-project/}
```

It has to be ready 30 seconds after each start, also when a paused conversation wakes. It
cannot say that it asks a person or keeps to a tool list, so its agents have no such tools:
ask the platform team to test it and put it on the platform's list. `env` is no place for a
secret, since every viewer reads it.

## How many

```bash
kubectl -n my-project describe resourcequota
```

`count/agents.api.kagent.dev` is the number of agents. When it is full, delete one, or have an
owner raise the limit. The annotation `holos.run/ask` says how.

## Delete one

Ask the person first. Its conversations go with it.

```bash
kubectl -n my-project delete agents.api.kagent.dev helper
```

When an owner turns agents off, those that are there stay and still answer. Nobody can make
or change one until it is on again.
