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
| `widest` | The widest block that an owner may allow, as the least length of a prefix, for `ipv4` and `ipv6`. Nothing reads it yet |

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
| `project-addresses-<project>` | `istio-ingress`, on the ingress Gateway | Refuses the names `*.<project>.<zone>` to the addresses that the lists close, in each zone in which a project has names |
| `platform-denied-pods`, `platform-denied-pods-<service>` | the project, on the pods | Refuses the denied callers |
| `platform-denied-waypoint`, `platform-denied-waypoint-<service>` | the project, at its waypoint | The same, since pods behind a waypoint see the waypoint as their caller |
| `platform-allowed-pods-<service>` | the project, on the pods | Lets the allowed callers in at the ports that do not speak HTTP, such as a database's |
| `platform-allowed-waypoint-<service>` | the project, at its waypoint | Lets them in at a Service with an HTTP port |

- **A port speaks HTTP** when the Service says so: `appProtocol`, or a port name that starts with `http`, `http2` or
  `grpc`. An allowed caller of such a port waits until the project has a waypoint.
- **The rule at the Gateway goes by the name in TLS**, and not by the host of the request. Istio compares a host with its
  port, and the client chooses the port. The name in TLS chooses the listener, and a listener of a project has the routes of that
  project alone. So a rule touches no name of the platform, and none that the Gateway passes through,
  such as the Kubernetes API's.
- **A name that passes through** (`*.<project>.ate.<domain>`) closes the connection. Each other name answers with 403.
- **The program writes only on a difference.** Each change of a policy at the Gateway makes the Gateway close the
  connections that it has, such as an MCP stream. So put the changes of `addresses` in one commit.
- **An admission policy** of the same name (`holos/components/ingress-gateway/project-access.cue`) holds the program to these
  names and shapes. It refuses the names that no project can have (`Projects.reserved`), a rule for everybody, and a change of another policy.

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
names of the platform, Argo CD's, Keycloak's and the Kubernetes API's, are not in any of these rules.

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

Then correct the lists in Git and merge. Read the lists that the program has, and start it again:

```sh
kubectl -n capabilities-access get configmap capabilities-access-settings -o jsonpath='{.data.access\.json}'
kubectl -n capabilities-access delete configmap stop
```

When only the program is away, nothing changes: each policy stays as it is.
