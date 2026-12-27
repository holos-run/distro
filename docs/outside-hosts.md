---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Hosts outside the cluster

This page is for a platform engineer. It says how to allow and deny the hosts outside the
cluster that a project's objects may name, and what the cluster refuses.

A project names a host when its app has to reach it, such as `github.com` in the
`egress` of a `Workload`. The cluster refuses the object unless the host is on a list. The lists are in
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
| `Issuer` (cert-manager) | the servers of `acme`, `vault` and `venafi` |
| `Service` | `externalName`, for the type `ExternalName` |

- It holds each namespace with a project's label (`holos.run/project`), for everyone who writes: a person,
  Argo CD or a controller. The lists of one project hold in the namespace of its name alone.
- A name of a Service of the cluster passes on no list: one with no dot, or one that ends in `.svc` or in `.svc.` and
  the cluster's domain. `Workload` is different, since it names those in `connections`.
- Names are compared in lower case and without the dot at the end. A project may not write a `*` or an
  address.
- A write that leaves the spec as it was passes. So a shorter list stops nothing that runs, and the project can
  delete it. **The next change of the object is refused.** Look for objects that name a host before you
  deny it.

A second policy, `outside-hosts-networkpolicies`, refuses a project's `NetworkPolicy` with an egress rule that
has no `to`, or whose `ipBlock` is not in the networks of the cluster's pods and Services. KRO and Substrate's controller may
write one, since those are the platform's own.

These rules are about what an object says. [The pods themselves](#the-pods-themselves) are held by others, on a
cluster that has them. These are not held:

- the images that a pod runs
- the kinds of External Secrets
- a `Policy` of Kyverno, which an owner may write, and whose `context` can call a URL

## When a project needs a host

The refusal names the kind, the object and the host:

```text
The Workload payments of the project shop may not use the host api.payments.example.com, which is
on no list of the cluster. Ask your platform team to allow it for the project.
```

Then:

1. Add the host to `allow` of the project. Use `allow` of the cluster only for a host that each project may reach.
2. Render, review and merge.
3. Write the object again. Argo CD does so by itself for one that is in Git.

## The pods themselves

A pod can call a host that no object names. On a cluster that sets `outsideHosts.holdPods`, the
`CiliumClusterwideNetworkPolicy` `outside-hosts-hold` closes the way out of the cluster for the pods of every
project. It comes from Git, so a new project is held from its first moment.

- **Everything in the cluster stays open**: its DNS, the model gateway, the databases, the stores, the collector
  and the API server. The mesh holds the pods of one project from those of another.
- **Nothing opens a host for a pod.** An app that calls a host runs as a `Workload` and names the host in `egress`.
  Substrate's egress gateway holds each `Workload` to the hosts that it names.

### Pods that only network policies open

Policies add up: what one opens, no other can close. The hold opens everything in the cluster, so a project's
`NetworkPolicy` that lets a pod call less than that does not work on a pod that is held.

Put the label `holos.run/network-policies-only: "true"` on such a pod. Then the hold opens nothing for it, and the
`NetworkPolicy` says all that it can call. The label opens nothing by itself, so nobody gets round the hold with it.
The workers of Substrate and the workspaces of Coder are held in the same way, by their own labels
(`OutsideHosts.network.ownPolicies`).

A `NetworkPolicy` that opens a way out by address stays open for its pods. The policy above refuses a new one from a
project, but not the ones that KRO and Substrate's controller write.

## Add a kind that names a host

1. Add the kind to `OutsideHosts.kinds`, with its version and the CEL of its hosts. `#HostFields` makes it
   from the paths of the fields.
2. Add cases to `TestOutsideHosts`.
3. Before the merge, find the objects of the kind in the projects of each cluster, and allow the hosts that they name.
