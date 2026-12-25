---
name: agents
description: Run an agent of a project's own on kagent, with a model and instructions, in the project's namespace. Use it when a person wants to make, change, talk to or delete an agent.
---

# Agents

An agent is an `Agent` in the project's namespace. It names a harness, which is the
program that runs it, and a template: its instructions and its model. The platform
puts the harnesses in the project when an owner turns agents on. This takes about a
minute.

## Ask the person first

- The project, when more than one could be meant.
- What the agent is for.

## Before you make one

List the harnesses and the models of the project:

```bash
kubectl -n my-project get harnesses
kubectl -n my-project get modelconfigs
kubectl -n my-project get egresspolicies
```

Use a harness from the list. If there is no `ModelConfig`, the project needs the
capability `model-access` first.

If there is an egress policy `telemetry`, name it in `egressPolicyRefs`, as below. By it
the agent's metrics and traces reach the platform, and the agent works without it too.
If there is none, leave `egressPolicyRefs` out: an agent that names a policy which is not
there does not become ready.

## Make or change one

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

An agent uses the models and the templates of its own project alone. For
instructions that several agents share, make an `AgentTemplate`, whose `spec` has the
same fields as `inline`, and name it in `template.ref`.

An agent uses a tool server through `tools` in its template. When it may use only some
of the server's tools, list them, and choose a harness that keeps to a list. This
prints `true` beside each one that does:

```bash
kubectl -n my-project get harnesses \
  -o custom-columns='NAME:.metadata.name,KEEPS TO A TOOL LIST:.metadata.annotations.harnesses\.holos\.run/tool-list'
```

On another harness an agent with a list does not become ready. Do not drop the list
to make it start without asking the person: the agent then gets every tool of the
server.

## See that it worked

```bash
kubectl -n my-project get agent helper -o yaml
```

The condition `Ready` in the status is `True` when it can answer. When it is not, its
message says why. The project's owners and editors talk to the agent on kagent's
page.

If the API server refuses the write, tell the person what it says. It names the
reason and whom to ask. Do not try another project.

## Delete one

Ask the person before you delete an agent. Its conversations go with it.

```bash
kubectl -n my-project delete agent helper
```

When an owner turns agents off, those that are there stay as they are. Nobody can make
or change one until it is on again.
