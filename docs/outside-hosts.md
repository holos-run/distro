---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Hosts outside the cluster

This page is for a platform engineer. It says how to allow and deny the hosts outside the
cluster that a project's objects may name, and what the cluster refuses. It is part of the
Tools_And_Outside_Services planning project.

A project names a host when its app has to reach it, such as `github.com` in an
`EgressPolicy`. The cluster refuses the object unless the host is on a list. The lists are in
`holos/clusters.cue`, so each change of them is a commit that someone reviews.

## The lists

`outsideHosts` of a cluster has them:

```cue
outsideHosts: {
	allow: ["packages.example.com", "*.docs.example.com"]
	deny: ["*.files.example.net"]
	projects: "shop": {
		allow: ["api.payments.example.com"]
		deny: ["packages.example.com"]
	}
}
```

| List | What it does |
| --- | --- |
| `allow` | Each project may name these hosts |
| `deny` | No project may name these hosts |
| `projects: <name>: allow`, `deny` | The same for one project, added to the lists of the cluster |
| `projects: <name>: stillUses` | Hosts that `deny` names and that this project used before. They stay open to it until it has moved |

- **A deny wins.** It wins over `allow` of the cluster and of the project. The render fails when a host in
  `allow` is denied too.
- **Write a name alone**: lower case, with no scheme, port or path. An address is refused.
- **`*` in `allow` stands for one label**, or a part of one: `*.example.com` allows `a.example.com`, and neither
  `a.b.example.com` nor `example.com`. The last two labels have no `*`.
- **`*` in `deny` stands for any characters**, dots too: `*.example.com` denies `a.b.example.com` too. Deny
  `example.com` beside it.
- **Take a host out of `stillUses`** when the project has moved. The render fails when nothing denies a host
  that is in it.

Every cluster denies the hosts of the model providers (`ModelProviderHosts`,
`holos/components/outside-hosts.cue`). A project uses a model through the model gateway
([Models through a gateway](project-capabilities.md#models-through-a-gateway)). Add a provider there, and not to a cluster.

## What the lists hold

The policy `outside-hosts`, of the component of the same name, reads these kinds
(`OutsideHosts.kinds`):

| Kind | Fields |
| --- | --- |
| `Workload` | `egress` |
| `EgressPolicy` (kagent) | `destinations` |
| `RemoteMCPServer` (kagent) | `url` |
| `ModelConfig` (kagent) | the address of its provider. Without one, the provider's own host |
| `ModelProviderConfig` (kagent) | `endpoint`. Without one, the provider's own host |
| `AgentTemplate`, `Agent` (kagent) | the Git repository or the bucket of a skill or a plugin |
| `Issuer` (cert-manager) | the servers of `acme`, `vault` and `venafi` |
| `Service` | `externalName`, for the type `ExternalName` |

- It holds each namespace with a project's label (`holos.run/project`), for everyone who writes: a person, an
  agent, Argo CD or a controller. The lists of one project hold in the namespace of its name alone.
- A name of a Service of the cluster passes on no list: one with no dot, or one that ends in `.svc` or in `.svc.` and
  the cluster's domain. `Workload` is different, since it names those in `connections`.
- Names are compared in lower case and without the dot at the end. A project may not write a `*` or an
  address.
- A `ModelConfig` that takes its address from a `ConfigMap` is refused, since the rule cannot read it.
- A write that leaves the spec as it was passes. So a shorter list stops nothing that runs, and the project can
  delete it. **The next change of the object is refused.** Look for objects that name a host before you
  deny it.

A second policy, `outside-hosts-networkpolicies`, refuses a project's `NetworkPolicy` with an egress rule that
has no `to`, or whose `ipBlock` is not in the networks of the cluster's pods and Services. KRO and Substrate's controller may
write one, since those are the platform's own.

These rules are about what an object says. They do not stop the traffic of a pod that names no host in an
object. These are not held either:

- the images that a pod runs, and a skill or a plugin that comes from an image registry
- the kinds of External Secrets
- a `Policy` of Kyverno, which an owner may write, and whose `context` can call a URL
- the provider's own host, for a kagent agent whose `ModelConfig` has a `baseUrl` for OpenAI or Anthropic. kagent
  opens the way to both

## When a project needs a host

On a cluster with the [platform broker](platform-broker.md), an owner of the project can approve most hosts. The refusal
says so, and has the host, the kind and the name to ask with:

```text
The EgressPolicy payments of the project shop may not use the host api.payments.example.com, which nobody
allowed for it. An owner of the project can approve it, on the page of the project in the Holos console or
with an assistant that is connected to the console. Ask for the host api.payments.example.com for the
EgressPolicy payments, and say why. Then write the object again.
```

An owner or an editor asks, in the section Outside hosts of the project's page or with the tool `request_host`.
An owner answers there or with `approve_host`. You do nothing, and [your lists still win](#what-an-owner-can-approve).

The refusal names you when no owner can approve the host, and on a cluster without the platform broker:

```text
The EgressPolicy payments of the project shop may not use the host api.payments.example.com, which is
on no list of the cluster. Ask your platform team to allow it for the project.
```

Then, or to allow a host without an approval:

1. Add the host to `allow` of the project. Use `allow` of the cluster only for a host that each project may reach.
2. Render, review and merge.
3. Write the object again. Argo CD does so by itself for one that is in Git.

## What an owner can approve

On a cluster with the [platform broker](platform-broker.md), the cluster can hold a host that an owner of the
project approved. The policy reads the approvals after `deny` and the model providers, so an approval opens
nothing that you deny.

An approval is for one object and one host, such as `EgressPolicy/payments/api.example.com` in the annotation
`holos.run/approved-hosts` of the project's namespace. It opens the host for that object alone, by its kind and
name. An owner cannot approve:

- a host that you deny, for all projects or for theirs
- a host of a model provider, or any host for a `ModelConfig` or a `ModelProviderConfig`
- a name in the cluster, an address or a wildcard

Tell the owners what an approval means: the app can then send any of its data to the host, and nothing here reads
what it sends. The console says so before an owner approves.

An approval of the kind `Pod` names the pods with that value of the label `app.kubernetes.io/name`. No rule here
reads it, since a pod names no host.

An approval that is taken back stops nothing that runs, as a shorter list does not. The next change of the object
is refused. [The hosts that the project's owners approved](platform-broker.md#the-hosts-that-the-projects-owners-approved)
says how the broker writes and records them.

## Add a kind that names a host

1. Add the kind to `OutsideHosts.kinds`, with its version and the CEL of its hosts. `#HostFields` makes it
   from the paths of the fields. Set `approvable: false` when no owner may approve a host for it.
2. Add cases to `TestOutsideHosts`.
3. Before the merge, find the objects of the kind in the projects of each cluster, and allow the hosts that they name.

`TestOutsideHostsFields` fails when a new release of kagent has a field that looks like a host and that the test does
not know.
