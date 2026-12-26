---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Who may call a project

This page is for a platform engineer. It says how to allow and deny the apps that call a
project's services, and the addresses from which a project's names can be reached. It also says how to
[take the rules away](#take-the-rules-away) when one of them does harm. It is part of the
Project_Claim_Waypoints planning project.

A project is closed to the other projects from its start, and its names at the ingress Gateway answer
everyone who can reach the Gateway. The lists on this page change that, for every project or for one. They
are in `holos/clusters.cue`, so each change of them is a commit that someone reviews.

## The lists

`projectAccess` of a cluster has them:

```cue
projectAccess: {
	callers: deny: [{project: "scratch"}]
	addresses: allow: ["192.0.2.0/24", "2001:db8:10::/48"]
	projects: "shop": {
		callers: {
			allow: [{project: "billing", serviceAccount: "invoices", service: "orders-db"}]
			deny: [{project: "billing", serviceAccount: "old-invoices", service: "web"}]
		}
		addresses: deny: ["192.0.2.128/25"]
	}
}
```

| List | What it does |
| --- | --- |
| `callers: allow` | The app may call the service: the pods of `project` that run as `serviceAccount` |
| `callers: deny` | The app may not, whatever an owner allows. Without a `serviceAccount` it is every app of the project, and without a `service` the whole called project |
| `addresses: allow` | The names of the project answer these blocks, and no other address |
| `addresses: deny` | The names of the project do not answer these blocks |
| `projects: <name>` | The same lists for one project, added to those of the cluster |
| `widest` | The widest block that an owner may allow, as the least length of a prefix, for `ipv4` and `ipv6` ([The policies of a project's owners](#the-policies-of-a-projects-owners)). The figure of a project replaces that of the cluster |

- **A deny wins.** The render fails when an entry of `allow` is denied for the same project too. A project can
  deny what every project allows.
- **An allow for every project closes every project** to each address that is not in the list. A project with
  `addresses: allow: ["0.0.0.0/0", "::/0"]` is open again.
- **A project without a list is not touched**, at the Gateway or in its namespace.
- **An allowed app needs a `ServiceAccount` of its own.** Pods that name none share `default`, so the lists refuse
  that name in `allow`.
- **Leave the service out of a deny to be sure.** The called project can make a second Service for the same pods. A
  deny that names a service holds its pods on their ports, and not a new port of the project's.
- **A denied app can still open the project's public names**, as everybody can. It then comes in through the ingress Gateway, and
  the pods see the Gateway as their caller. A deny holds the calls inside the cluster. Close the names with
  `addresses`, or leave them behind their sign-in.
- **The platform's namespaces are no projects.** The render refuses them in the lists. The platform's own callers are in
  `ProjectCallers` (`holos/components/project-callers.cue`).
- **Pods of the cluster** that call a project's name at the Gateway come from the addresses of the cluster's pods.
  Add that block to an `allow` list when they have to.
- **Address blocks need the client's address.** The render fails on a cluster whose Gateway sees the address of a node
  (`ingress.loadBalancer.keepsClientAddress`).

## What holds them

The program `capabilities-access` reads the lists and writes `AuthorizationPolicy` objects
(`Capabilities.access`, `holos/components/project-access.cue`). A project that is claimed in the console is not in
Git, so Git cannot have its policies. A new project has its policies some seconds after its namespace.

| Policy | Where | What it does |
| --- | --- | --- |
| `project-addresses-<project>` | `istio-ingress`, on the ingress Gateway | Refuses the names `*.<project>.<zone>` to the addresses that the lists and the owners' blocks close, in each zone in which a project has names |
| `platform-denied-pods`, `platform-denied-pods-<service>` | the project, on the pods | Refuses the denied callers |
| `platform-denied-waypoint`, `platform-denied-waypoint-<service>` | the project, at its waypoint | The same, since pods behind a waypoint see the waypoint as their caller |
| `platform-allowed-pods-<service>` | the project, on the pods | Lets the allowed callers in at the ports that do not speak HTTP, such as a database's |
| `platform-allowed-waypoint-<service>` | the project, at its waypoint | Lets them in at a Service with an HTTP port |
| `platform-approved-<caller project>-<service>-<hash>` | the project, at its waypoint | Lets in one app that [an owner approved](#what-an-owner-approves-in-the-console), at one Service |
| `platform-waypoint` | the project, at its waypoint | Lets the project itself in |
| `platform-waypoint-callers-<service>` | the project, at its waypoint | Lets in whom the platform lets in at the pods, such as the ingress Gateway at a sign-in proxy |

- **A port speaks HTTP** when the Service says so: `appProtocol`, or a port name that starts with `http`, `http2` or
  `grpc`. An allowed caller of such a port waits until the project's waypoint answers, about 30 seconds.
- **The rule at the Gateway goes by the name in TLS**, and not by the host of the request. Istio compares a host with its
  port, and the client chooses the port. The name in TLS chooses the listener, and a listener of a project has the routes of that
  project alone. So a rule touches no name of the platform, and none that the Gateway passes through,
  such as the Kubernetes API's.
- **A name that passes through** (`*.<project>.ate.<domain>`) closes the connection. Each other name answers with 403.
- **The program writes only on a difference.** Each change of a policy at the Gateway makes the Gateway close the
  connections that it has, such as an MCP stream. So put the changes of `addresses` in one commit.
- **An admission policy** of the same name (`holos/components/ingress-gateway/project-access.cue`) holds the program to these
  names and shapes. It refuses the names that no project can have (`Projects.reserved`), a rule for everybody, and a change of another policy.

## The waypoint of a project

A waypoint is a proxy of the mesh in front of the Services of one project. It reads the path and the method of a call,
which the pods' own guard, ztunnel, does not. The program makes one, the Gateway `waypoint` in the project's namespace, when a rule there needs it:

- the lists allow a caller at a Service that has a port that speaks HTTP; or
- an owner approved one there; or
- a policy of the project's owner has a `targetRefs` to such a Service, or to the Gateway `waypoint`. The second is for every
  such Service.

When the last such rule goes, the program takes the waypoint away.

- **The order is fixed**: the rules, the waypoint, and only when one of its pods answers, the labels
  `istio.io/use-waypoint` and `istio.io/ingress-use-waypoint` on the Service. A waypoint without a rule would let every
  project in, and the pods behind it would take the calls for the project's own. A second guard holds that too:
  `waypoints-closed`, in `istio-system`, lets nobody in at a waypoint that has no rule.
- **Requests from outside go through it too.** For an app behind sign-in, the waypoint is in front of the sign-in proxy. The rule of an owner
  belongs on the Service of that proxy: the Service behind it takes calls from the proxy alone, and
  does not go through the waypoint.
- **The pods see the waypoint as their caller.** So a rule about a caller belongs at the waypoint.
- **Two pods** run on different nodes, and `sizing.waypoint` of a cluster changes that. The project's quota has
  [room for them](../holos/README.md) on top (`holos.run/waypoint-room`).
- **It logs each refusal**, with the ID of the request, as the ingress Gateway does.
- **Nobody else writes its pods.** They are out of ambient, so the admission policies `project-pods-stay-in-the-mesh` and
  `project-waypoints` (`holos/components/istio-cni/mesh_guard.cue`) let istiod and Kubernetes alone make them.

The annotation `holos.run/waypoint` of the namespace says how it is:

```sh
kubectl get namespaces -l holos.run/project -o custom-columns='PROJECT:.metadata.name,WAYPOINT:.metadata.annotations.holos\.run/waypoint'
```

| State | What it means |
| --- | --- |
| `Starting: <reason>` | The waypoint is on its way. No Service goes through it yet |
| `Ready: <services>` | These Services go through it. Those after `Soon:` follow within a minute |
| `NotReady: <reason>` | None of its pods answers. **No call reaches the Services that it names**, since a way around it would also be a way around its rules |
| `Stopping: no rule needs it` | It goes, after the Services have left it |

**A changed rule can need 45 seconds** at a waypoint in use, on a connection that was open before the change. New
connections follow the new rule at once. That does not help a caller from outside: the ingress Gateway keeps its own connections to
the waypoint, so for some seconds a call can get the old answer after another one got the new.

## What an owner approves in the console

A person who wants to call another project does not have to know Istio. They ask, and an owner of the called project
answers where they already work: on the project's page, or in Claude, which asks them first.

| | Who asks | Who answers | What it becomes |
| --- | --- | --- | --- |
| An app of another project, at one Service, with the methods and the paths | An owner or an editor of the calling project | An owner of the called project | The policy `platform-approved-...`, the same that an owner can write by hand |
| A block of addresses for the project's names | An owner or an editor of the project | An owner of it | A block in `project-addresses-<project>`, beside those of `addresses: allow`. **The first one closes the names to every other address** |

The approval comes to the cluster in the signed record of the console. The platform broker writes it to the project's
root (`spec.approvedAccess`), and from there it is the annotation `holos.run/approved-access` of the namespace. In a project claimed in Git
the broker writes the annotation itself. `capabilities-access` reads the annotation, and its admission policy refuses a policy
`platform-approved-...` that the annotation does not have. So the cluster holds the approvals when the console does not answer.

**Your lists win.** A `callers: deny` or an `addresses: deny` that covers an approval takes its policy away, and the owner sees
that the platform team denies it. The approval stays, and opens again when the deny goes. `widest` holds for a
block here too.

See the approvals of a project and what came of each:

```sh
kubectl get namespace shop -o jsonpath='{.metadata.annotations.holos\.run/approved-access}{"\n"}{.metadata.annotations.holos\.run/access-state}{"\n"}'
```

`held` in the second line has those that let somebody in, and `refused` the others with the reason:

| Reason | What it means |
| --- | --- |
| `DENIED` | Your lists deny it |
| `CALLER_GONE` | The calling project is released or away, or its namespace is newer than the approval |
| `SIGN_IN` | The Service is behind the platform's sign-in, which an app of another project does not pass |
| `NO_SERVICE` | The project has no such Service with an HTTP port and pods |
| `TOO_WIDE` | The block is wider than `widest` |
| `NOT_TAKEN` | The approval is for the project itself |

- **A released project's approvals end.** The number in an approval of an app is when the owner approved it. A namespace that is newer
  belongs to somebody else, who claimed the name later, so the program lets nobody in. The console ends the approval too.
- **An approval in a production project** needs no merge. The pods and the Services still come from Git alone.
- **Asking tells nobody what a project has.** The answer to a wrong name is the same as that to one that nobody approves.

## The policies of a project's owners

An owner writes Istio's own `AuthorizationPolicy` in the project, on a cluster that offers the capability `access-rules`
(`holos/clusters.cue`). marina offers it to every project. It is for one service at a time, and the lists above stay yours: a
`callers: deny` wins over an owner's `ALLOW`. The capability's instructions (`holos/access-rules/SKILL.md`) are what a person or an
agent reads.

| What holds an owner | Where |
| --- | --- |
| `targetRefs` names a Service of the project or its waypoint. A `selector` is refused, since a rule at the pods would open them around the waypoint | The rules `capability-access-rules-authorizationpolicies.security.istio.io` (`holos/components/ingress-gateway/access-rules.cue`) |
| `ALLOW` and `DENY` alone, and no annotation of Istio's, such as the one for a dry run | The same |
| An `ALLOW` names each caller in full: a project and a `ServiceAccount`, and not `default`. A namespace of the platform is refused | The same |
| Or it names the ingress Gateway together with `remoteIpBlocks`, none wider than `widest` | The same |
| An `ALLOW` opens no service behind the platform's sign-in to another project. The render knows those from the claims' routes | The same |
| Only the owners write the kind. Editors and viewers read it | The ClusterRole `capability-access-rules-edit`, which only `admin` has, and `project-root-pairing` for a project of the console |
| Nobody in the project writes a policy of the platform's, or gives a policy its name or its marks | The admission policy `platform-access-rules` |

- **A refusal names the field** and what to write instead.
- **These rules hold you too**, but for the cluster's break-glass credential (`system:masters`). Put a policy of the platform's in
  Git, in the claim's own Application, or let KRO or `capabilities-access` write it.
- **A caller on Agent Substrate cannot be named.** The mesh sees the apps of every project there as one caller, `atenet-egress`. Where
  the platform lets it in, as at a cache, a rule of Substrate holds the projects apart, and the platform writes both.
- **No limit holds the owner who wants around them.** An owner can run a pod that passes calls on. The rules stop a mistake, and
  they make each opening an object that you can list:

  ```sh
  kubectl get authorizationpolicies -A -l '!kro.run/owned,app.kubernetes.io/managed-by notin (capabilities-access,capabilities-access-waypoint)'
  ```

- **Release a project, and its name is free.** An `ALLOW` that an owner wrote and that names it then lets in whoever claims the name later.
  List the policies that name it before you give the name away. An approval in the console ends by itself.
- **Keep the `Capability`** `access-rules` in `holos-api` while the rules are on the cluster. Without it every create of
  the kind is refused, the platform's own too, and a new project does not become ready. To stop owners, set `access: "Withdrawn"`.

To allow wider blocks in one project, set `projects: "shop": widest: ipv4: 16`.

## What an owner sees of a refusal

The capability `refused-calls` has the commands that read the refusals of a project, what each reason means, and how to look an
address up before somebody allows it. Its instructions are `holos/refused-calls/SKILL.md`. marina offers it to every project.
A cluster that offers it offers `telemetry` and `access-rules` too. Whoever may read the project's logs reads these lines.

| Who refused | What the caller gets | Where the line is written | Whose the line is |
| --- | --- | --- | --- |
| The ingress Gateway | 403 with a request ID | `istio-ingress` | The project in whose zone the called name is |
| A waypoint | 403 with a request ID. The Gateway writes no line for it | the project's namespace | The project's |
| ztunnel, at a pod without a waypoint | The connection closes, with no ID | `istio-system` | The project of the pod that was called |

- **The collector says whose a line is** ([README](../holos/README.md), Logs). A line that it cannot match stays with the platform, and a platform engineer
  reads it with the command there. Such a line is one about a platform's name, or about a name that passes through
  (`*.<project>.ate.<domain>`), whose connection closes at the Gateway.
- **The lines hold addresses of people.** They are kept as long as the other logs.
- **The platform looks no address up by itself.** That would tell another company who calls a project. A person decides it, and runs the
  command of [public-names.md](public-names.md).

## Change a list

1. Change `projectAccess`, render, review and merge. Merge the site's own render with it
   ([Sites](sites.md)): the lists are in the program's `ConfigMap`.
2. The program reads the lists each minute. The kubelet can need a minute more to give it the new file.
3. See what it wrote, and what it could not do:

   ```sh
   kubectl get authorizationpolicies -A -l app.kubernetes.io/managed-by=capabilities-access
   kubectl -n capabilities-access logs deploy/capabilities-access | grep -E "WARN|ERROR"
   ```

A line with `a rule of a project is not in place` names the project and the reason, such as a Service that does not
exist, or a caller that is not a project of the cluster. A line with `the rules of the projects stay as they are` says that
the program could not read the lists or the cluster. It looks again after 10 seconds.

**Do not close yourself out.** Your own address has to be in `addresses: allow` for each project whose names you use. The
names of the platform, Argo CD's, Keycloak's and the Kubernetes API's, are not in any of these rules. An owner who
closes a project to themselves takes the block back in the console, which is not in them either.

## Take the rules away

Do this when a rule closes something that has to answer. It opens the projects' names to every address, and takes back
each allow and deny of a caller. The projects stay closed to each other by `refuse-other-projects`.

Set `KUBECONFIG` to the cluster's admin kubeconfig and run:

```sh
kubectl -n capabilities-access create configmap stop
kubectl delete authorizationpolicies -A -l app.kubernetes.io/managed-by=capabilities-access
```

While the `ConfigMap` `stop` exists, the program takes away every policy that it wrote and writes none. The first
command alone does it in a minute. The second does it at once, and also when the program does not run. Argo CD does not
undo either: nothing in Git has these objects. A merge or a promotion does not undo them.

Make sure that the list is empty after a minute:

```sh
kubectl get authorizationpolicies -A -l app.kubernetes.io/managed-by=capabilities-access
```

The waypoints go in some two minutes: first the labels of the Services, so that no call is lost, and then the rest. When the
program does not run, take the Services away from their waypoints yourself. The pods then refuse the callers that only
the waypoint let in:

```sh
kubectl label services -A -l istio.io/use-waypoint=waypoint istio.io/use-waypoint- istio.io/ingress-use-waypoint-
```

With the program running and no `stop`, it puts the labels back.

Then correct the lists in Git and merge. Read the lists that the program has, and start it again:

```sh
kubectl -n capabilities-access get configmap capabilities-access-settings -o jsonpath='{.data.access\.json}'
kubectl -n capabilities-access delete configmap stop
```

When only the program is away, nothing changes: each policy stays as it is.
