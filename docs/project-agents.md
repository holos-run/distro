---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Agents in a project

This page is for a platform engineer. It says how a project turns agents on, what the
platform then puts there, and how to offer it. It is part of the Agents_With_Kagent
planning project.

An owner of a project enables the capability `agents` in the console. Within about two
minutes the project can run agents. Nobody changes Git, and kagent does not restart, so
no other project notices.

## What the project gets

The kit of the capability ([Set up a project](project-kits.md)) has these, in this order:

| Object | Where | What for |
| --- | --- | --- |
| `RoleBinding` `kagent-controller` | the project | kagent's rights there. It has none on the whole cluster |
| `WorkerPool` `agents`, with no worker | the project | the pool that a `Harness` names |
| `WorkerPool` `<class>-<project>` | `ate-workers` | the project's own workers |
| `EgressPolicy` `telemetry`, where the cluster runs `opentelemetry-gateway` | the project | the way for an agent's metrics and traces ([Agents of kagent](../holos/README.md#agents-of-kagent)) |
| a `Harness` for each entry that it may use | the project | the programs that run an agent ([The list of harnesses](../holos/README.md#the-list-of-harnesses)) |
| an entry in the `ConfigMap` `kagent-namespaces` | `kagent` | kagent watches the project, and its owners and editors may use its agents on kagent's page |

There is no key of a model in the project. An agent reaches the model gateway with a token
of its own (`actorJwt`), so the capability `model-access` has to be on too.

On kagent's page the project's people make and change `Agent` and `AgentTemplate` objects,
and nothing else. kagent's rights in a project that turned agents on do not let it write
a Secret or a ConfigMap there.

## Offer it

```cue
providers: holosAPI: capabilities: agents: _Agents & {
	access: "Limited"
	projects: ["my-project"]
}
agents: workers: {
	sandboxClass: "microvm"
	projects: "my-project": 2
}
```

`count` is how many workers a project has, 1 unless it is set, and `projects` sets another
count for one project. One worker runs one agent at a time. It is a limit for the project,
and no reservation on the node.

`agents.workers` is what turns this on for the cluster. It needs `liveNamespaces` and
`authorizer` of `pins.kagent`, and `pins.capabilities.projects`. The render fails without
them, and names them.

A project that is claimed in Git with `kagent: true` has its objects from Git, so the
program leaves it alone. The admission rule holds it as any other, so the cluster has to
offer it the capability and enable it (`enabledProjects`). The render says so when it does
not.

## Turn it off

An owner disables the capability in the console. The agents that are there stay and still
answer. A new one, and a change to one, is refused, also from kagent's page. When the owner
enables it again, all goes on.

## Limits of this version

- kagent runs one replica with no leader election, since a lost lease restarted it and cut
  open requests. A new version of kagent stops it for a few seconds.
- A new project waits up to a minute for the kubelet to bring the changed list to kagent.
- The network rules of the A2A front and of the claims' own ModelConfigs are for the claims
  in Git alone.

## Check it

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n $project get rolebinding,harness,egresspolicies,workerpool,agents
kubectl -n ate-workers get workerpool -l holos.run/project=$project
kubectl -n kagent get configmap kagent-namespaces -o yaml
kubectl -n kagent logs deploy/kagent-controller | grep '"namespace"'
```

`watching a namespace` in the last one says that kagent has the project. A project whose
rights are missing is logged there too, and holds up no other.
