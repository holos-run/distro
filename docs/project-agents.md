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
and nothing else. They write a `Harness` with their own rights. kagent's rights in a project that turned agents on do not let it write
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

## What a project may write

The rules are in `holos/components/kagent/agents.cue`. They hold for `kubectl`, for Argo CD, and for kagent's page and
API, which write as kagent's controller. A field that the rules do not name is refused.

| Kind | Rule |
| --- | --- |
| `Agent`, `AgentTemplate` | Each reference is in the project. The instructions, a description and the list of tools have a limit. No text comes from a `ConfigMap`. Skills and plugins come from an approved source |
| `Harness` | The type `byo`, with an image that a `Workload` may use, by digest. The worker pool is `agents`, and the snapshots are under the project's own prefix |
| `ModelConfig` | It points at the model gateway (`holos/components/modelconfigs.cue`, the capability `model-access`) |
| `ModelProviderConfig`, `SandboxTemplate` | Refused, and the refusal says what to write instead |

A project claimed in Git may keep the first three rows in its manifests, and one claimed in the console may sync them from
its repository.

```cue
agents: limits: {
	systemPrompt: 32768 // characters
	description:  1024
	tools:        20
	gitSources: ["https://github.com/my-org/"]
}
```

These numbers are the defaults. `gitSources` is empty by default: then a skill comes from an image alone, whose
registries are those of a `Workload` (`capabilities.limits.workload.imagePrefixes`). A skill tells an agent what to do, so
name only owners whom you trust. The project also has to be able to name the host
([Hosts outside the cluster](outside-hosts.md)).

How many agents a project has is a figure of its quota, `count/agents.api.kagent.dev`: 10, and at most 40
(`claimQuota`). An owner raises it as any other.

Two rules are kagent's own, since admission cannot see the other objects that they need. An `Agent` does not become ready:

- with an approval or a tool list that its harness does not declare (`UndeclaredByHarness`);
- when a tool that waits for a person can also be reached without one, through a second `RemoteMCPServer` with the same
  address (`ApprovalPassedBy`).

**An agent from before a rule** goes on as it is. The next change to its spec has to obey the rule.

### A team's own harness that asks a person

A project's own `Harness` cannot say that it waits for an approval, or that it keeps to a tool list. When a team needs that,
test its image: see it wait, and see it keep to the list. Then add an entry for it to
[the list of harnesses](../holos/README.md#the-list-of-harnesses), with `projects` naming the team's project, and have the
team name the new entry in its agents.

## Turn it off

An owner disables the capability in the console. The agents that are there stay and still
answer. A new one, and a change to one, is refused, also from kagent's page. When the owner
enables it again, all goes on.

## Limits of this version

- kagent runs one replica with no leader election, since a lost lease restarted it and cut
  open requests. A new version of kagent stops it for a few seconds.
- A new project waits up to a minute for the kubelet to bring the changed list to kagent.
- The network rules of the claims' own ModelConfigs are for the claims in Git alone.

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
