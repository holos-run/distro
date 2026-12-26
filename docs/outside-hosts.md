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

These rules are about what an object says. [The pods themselves](#the-pods-themselves) are held by others, on a
cluster that has them. These are not held:

- the images that a pod runs, and a skill or a plugin that comes from an image registry
- the kinds of External Secrets
- the receivers of a project's alerts, which have [a list of their own](project-alerts.md#for-the-platform-team)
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

An approval of the kind `Pod` names the pods with that value of the label `app.kubernetes.io/name`. It counts on a
cluster that holds [the pods themselves](#the-pods-themselves), and opens nothing on another.

An approval for an object that is taken back stops nothing that runs, as a shorter list does not. The next change of
the object is refused. One of the kind `Pod` closes the host at once. [The hosts that the project's owners approved](platform-broker.md#the-hosts-that-the-projects-owners-approved)
says how the broker writes and records them.

## The pods themselves

A pod can call a host that no object names. On a cluster that sets `pins.capabilities.hosts`, policies of Cilium
hold the pods of each project to the same lists and approvals.

| What | Written by | What it does |
| --- | --- | --- |
| `outside-hosts-hold`, a `CiliumClusterwideNetworkPolicy` | Git | Closes the way out of the cluster for the pods of the projects |
| `outside-hosts-watch` | Git | Shows the names that the pods of the watched projects look up, and closes nothing |
| `outside-hosts-gateway` | Git | The same as one of the two, for Substrate's egress gateway |
| `outside-hosts`, a `CiliumNetworkPolicy` in each project and in `ate-system` | `capabilities-hosts` | Opens the hosts of the lists and of the approvals |

Git closes and the program opens. So a new project is held from its first moment, and also while the program is
down. A project that has to keep a host needs it in a list or in an approval.

- **Everything in the cluster stays open**: its DNS, the model gateway, Temporal, the databases, the stores, the
  collector and the API server.
- **A host is open with TLS on port 443 alone.** The pod must look up the name, call the address that it got, and
  say the same name in the handshake. Another host behind the same address stays closed.
- **A name that is not open is not looked up.** The cluster's DNS refuses it, and the pod gets no address.
- **An approval of the kind `Pod`** opens its host for the pods with that value of the label
  `app.kubernetes.io/name`, and not for the pods beside them. It counts within seconds.
- **An approval that is taken back, and a new deny, close the host.** The calls that are open stop too. A change of
  the lists takes about two minutes after Argo CD wrote it.
- **An entry with a `*` that a deny takes a part of** stays closed as a whole, for the pods. The log of the program
  names it. Write the hosts one by one.
- **The egress gateway** gets the hosts of all projects together, on each port. It holds each actor to the actor's own
  policy itself.

### Pods that only network policies open

Policies add up: what one opens, no other can close. The hold opens everything in the cluster, so a project's
`NetworkPolicy` that lets a pod call less than that does not work on a pod that is held.

Put the label `holos.run/network-policies-only: "true"` on such a pod. Then the hold opens nothing for it, and the
`NetworkPolicy` says all that it can call. The label opens nothing by itself, so nobody gets round the hold with it.
The workers of Substrate and the workspaces of Coder are held in the same way, by their own labels
(`OutsideHosts.network.ownPolicies`).

A `NetworkPolicy` that opens a way out by address stays open for its pods. The policy above refuses a new one from a
project, but not the ones that KRO and Substrate's controller write. A `NetworkPolicy` that opens port 53 lets
its pods look up every name, and opens no way to it.

### What the pods call

The program reads the flow log of Cilium, and writes what it saw in the `ConfigMap` `outside-hosts` of each project:

```sh
kubectl -n <project> get configmap outside-hosts -o jsonpath='{.data.message}{"\n"}{.data.hosts\.json}'
```

- `open` has the hosts that are open, and `used` those that the pods called, with the app, the last pod and the last
  day. An entry with `open: false` is closed, or will be when the project is held. It stays for 45 days.
- An entry without a `port` is a name that the DNS refused.
- `networkPoliciesThatOpenAWayOut` and `networkPoliciesThatHoldLess` are the two cases of the section above.
- The program logs the first call of each host with `holos.project`, so the log store has the list of all projects.
  A call at a time when the program was down for long is not in the list.

### A tool server that downloads its package

A tool server of ToolHive (`MCPServer`) whose image starts with `npx` or `uvx` can download its package each time that
it starts, from `registry.npmjs.org` or `pypi.org`. **In a project that is held, the download is refused, and the tool
server does not start.** A call that a tool makes to a host outside the cluster is refused in the same way.

The best answer to the download is an image that has the package in it, such as those of Stacklok's
[dockyard](https://github.com/stacklok/dockyard). It needs no host, and it runs the same version after each start.

To open a host for a tool server:

1. Give its pod a name. ToolHive puts no label `app.kubernetes.io/name` on the pod, and an approval of the kind `Pod`
   goes by that label. Set it in the `MCPServer`. The pod restarts:

   ```yaml
   spec:
     podTemplateSpec:
       metadata:
         labels:
           app.kubernetes.io/name: orders-tools
   ```

   Use a name that no other app of the project has, since the approval opens the host for each pod with it. Do not
   use `mcpserver`, which is the name on the proxies of all tool servers.
2. Ask for the host for the `Pod` `orders-tools`, in the console or with `request_host`. An owner of the project
   approves it, which adds `Pod/orders-tools/registry.npmjs.org`. Or allow the host for the project in
   `holos/clusters.cue`, which opens it for each pod of the project.
3. Read `used` in the `ConfigMap` for more hosts. A package manager can need a second one: `uvx` gets the files from
   `files.pythonhosted.org`. Each is an approval of its own.

The tool server starts by itself with its next try, once each host that it needs is open.

### Hold a project

A project in `outsideHosts.watched` of `holos/clusters.cue` is not held yet. A project that is not there is. List every
project that exists when you first set the pin, and set `watchedGateway: true`. Then, for each project:

1. Wait until the jobs that run once a week have run, and read the `ConfigMap`.
2. For each entry with `open: false`, allow the host, or ask an owner of the project to approve it for the app. Send
   them the `message` of the `ConfigMap`, which says how.
3. Look for a `NetworkPolicy` in `networkPoliciesThatHoldLess`, and put the label on its pods.
4. Take the project off the list, render, review and merge. Argo CD changes the policies, and no pod restarts.
5. Read the `ConfigMap` again after a day. To undo it, put the project back on the list.

Take the gateway off with the last project: it has the hosts of them all.

### Take the policies away at once

The lookups of these pods, the watched ones too, go through the DNS proxy of Cilium. If names fail or are slow for
them, take the policies away. Argo CD puts back what you delete, so pause it first. **This opens every host for
every project** until you put the policies back.

```sh
for a in argocd-apps outside-hosts capabilities; do
  kubectl -n argocd patch applications.argoproj.io $a --type merge -p '{"spec":{"syncPolicy":{"automated":null}}}'
done
kubectl -n capabilities-hosts scale deployment capabilities-hosts --replicas=0
kubectl -n capabilities-hosts wait --for=delete pod -l app=capabilities-hosts --timeout=60s
kubectl delete ciliumclusterwidenetworkpolicies.cilium.io --ignore-not-found \
  outside-hosts-hold outside-hosts-watch outside-hosts-gateway
kubectl delete ciliumnetworkpolicies.cilium.io -A --field-selector metadata.name=outside-hosts
```

The program's own policies have rules for DNS too, so delete them with the others, and stop the program first, since
it writes them again. No pod has to restart. A promotion or a sync of `argocd-apps` in this time puts it all back.

To put the policies back, or to keep them away, change `pins.capabilities.hosts` or the lists in Git first. Then turn
the automation on again on `argocd-apps`, which gives the other two theirs with its next sync:

```sh
kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
  "spec":{"syncPolicy":{"automated":{"prune":true,"selfHeal":true}}},
  "operation":{"sync":{"prune":true,"syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
```

## Add a kind that names a host

1. Add the kind to `OutsideHosts.kinds`, with its version and the CEL of its hosts. `#HostFields` makes it
   from the paths of the fields. Set `approvable: false` when no owner may approve a host for it.
2. Add cases to `TestOutsideHosts`.
3. Before the merge, find the objects of the kind in the projects of each cluster, and allow the hosts that they name.

`TestOutsideHostsFields` fails when a new release of kagent has a field that looks like a host and that the test does
not know.
