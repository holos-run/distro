---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Capabilities that a project uses with an object

This page is for a platform owner. It says how a cluster offers a project a
workload, a database, a cache, a bucket, a search index, the use of a model, a
namespace on Temporal or a preview of a pull request, who may use each, and how to
limit them. It is part of the Capabilities_And_Controls planning project.

A project asks for one with an object of the group `capabilities.holos.run` in
its own namespace, with `kubectl`, in Git or with the tools of the cluster's
connector, and reads the result from the object's status. No object names what
makes it real. That is the provider, which the platform owner picks here.

**Each has a provider**, on marina, in `capability-lab` and `tax-assistant` ([Workloads on Agent Substrate](#workloads-on-agent-substrate),
[Databases and caches in the cluster](#databases-and-caches-in-the-cluster),
[Buckets in the cluster](#buckets-in-the-cluster),
[Search indexes in the cluster](#search-indexes-in-the-cluster),
[Models through a gateway](#models-through-a-gateway),
[Temporal namespaces](#temporal-namespaces),
[Previews of pull requests](#previews-of-pull-requests)).

| Capability | Kind | Short name |
| --- | --- | --- |
| `workloads` | `Workload` | `hwl` |
| `databases` | `Database` | `hdb` |
| `caches` | `Cache` | `hcache` |
| `buckets` | `Bucket` | `hbucket` |
| `search-indexes` | `SearchIndex` | `hsearch` |
| `model-access` | `ModelAccess` | `hmodel` |
| `temporal` | `TemporalNamespace`, and `WorkerDeployment` of Temporal's own | `htemporal` |
| `pull-request-previews` | `Preview`, `PreviewRepository` | `hpreview`, `hpreviewrepo` |

Say the group in full in a script, such as `databases.capabilities.holos.run`:
CloudNativePG has `databases` too, and the Holos API has `buckets`.
`PreviewSource` is a kind of the platform's own. It connects a repository
to a project, and no project role may write it. An owner of a project asks for one
with a `PreviewRepository`
([Let owners connect repositories](pull-request-preview-sources.md#let-owners-connect-repositories)).
`SharedSet` (`hset`) is the data that previews share
([Data that previews share](pull-request-previews.md#data-that-previews-share)). The
platform writes it, and a project's owners and editors may only delete one.

## Where things are

| What | Where |
| --- | --- |
| Who may use each, whom to ask, the provider, and the limits | `capabilities` of the cluster in `holos/clusters.cue` (`#ProjectCapabilities`) |
| The version, and the switch | `capabilities` in `holos/pins/<cluster>.cue` |
| The shape that other components read | `Capabilities` in `holos/components/capabilities.cue` |
| The kinds, the roles, the rules and each definition | the private `holos-run/capabilities`, vendored in the site directory's `cue/components/capabilities/` ([A site's own component](sites.md)) |

## With the tools of the connector

A person whose client has no shell uses each of these through the Holos API,
which also serves `/mcp`. One set of tools gets, lists, makes, changes and
deletes the objects of every kind that a `Capability` names, and reads the log
of a workload. So a new capability needs no change of the Holos API.

- `GetCapability` returns the instructions and, as `object_types`, the kinds.
  `GetObjectType` returns the schema of a kind.
- **The same rules as `kubectl` hold.** The Holos API asks the `Capability` first
  and then writes as the person, so the project's roles, the limits and the
  admission rules decide.
- **A kind that no `Capability` names is refused**, such as a Secret, `PreviewSource`
  or `SharedSet`. No tool returns the content of a Secret: a status names it.
- **A person needs a role in the project now.** The Holos API compares them with the
  people of the claim, so a removed person is refused at once, not when their
  token ends.
- **Keep a `Capability` that you withdraw** until no project has an object of it.
  Without the `Capability`, the tools do not reach what is left.

## In the console

The console lists what a project made with each capability, for the members of
the project: the name, the state and the age. A preview also has a link to its
URL and one to its pull request, by repository and number. An owner or an editor
can make a database, a cache, a bucket, a search index or a model access there with
a form, and change the size of the first two and of a search index. An owner can
make the project's Temporal namespace, and change its retention.

- **Nothing else leaves the cluster.** The broker reports the fields that a list or a
  form names. None is a connection, a reference to a Secret or a message, so the
  reason of a failure is only in `.status.message` on the cluster.
- **A form offers only what the cluster takes**: the sizes up to its limit, its version
  of PostgreSQL, the model providers that some project may use, and the retentions up
  to its limit.
- **The change is the person's own.** The project's roles, the limits and the admission
  rules decide, as they do for `kubectl`.
- **A workload and a preview have no form.** A form cannot fill in the containers of a
  workload, and each pull request gets its preview by itself. The form of the previews
  connects a repository, which only an owner of the project may do.
- **An owner or an editor deletes an object there too**, one at a time, also while the
  capability is off. An owner alone deletes the Temporal namespace and the connection
  of a repository. An object that Git or another object makes again has no delete
  ([Objects that people delete in the console](delegated-writes.md#objects-that-people-delete-in-the-console)).

The lists and the forms are part of each definition. The broker reads the kinds with
the ClusterRole `holos-broker-project-objects-project-capabilities`. The kinds that a
form may write are in `Capabilities.forms`, and the kinds that a person may delete in
`Capabilities.deletes` (`holos/components/capabilities.cue`).

## Offer one

```cue
capabilities: offered: databases: {
	access: "Limited"
	projects: ["my-project"]
	contact: "the platform team"
}
```

`provider` names what makes the objects real, and is `none` unless it is set.

The access is `Limited` unless it is set, so an entry with no more offers the
capability to nobody. `Open` offers it to every project. The entry renders a
`Capability` in the Holos API's namespace, which the catalog shows, and
`#CapabilityAdmission` refuses a create by any other project
([its table](../holos/README.md#the-admission-rule-of-your-own-capability)).
The rule is there for each capability, offered or not. To take one away, set
`access: "Withdrawn"`, and remove the entry when no project has an object.

A capability whose controller needs something in each project, as agents do, has a kit
([Set up a project when it turns a capability on](project-kits.md)).

## Limits

`capabilities: limits` are the most that one object may ask for. They hold for
everyone who writes one, a controller and Argo CD too.

| Limit | What it holds |
| --- | --- |
| `workload.containers`, `cpu`, `memory` | the containers of one Workload, and their CPU and memory together, in its template too |
| `workload.imagePrefixes` | the starts of the images that a Workload may run, or mount as a volume. With none, it runs none |
| `database.size`, `searchIndex.size`, `cache.memory` | one object's storage or memory. A search index holds its storage in memory, and takes 4Gi more |
| `bucketStore.size` | all the buckets of one project together. A write to a full store fails |
| `temporalNamespace.retentionDays` | how long a `TemporalNamespace` may keep the history of a closed workflow, 30 days unless set |
| `modelAccess.modelProviders` | the model providers that a `ModelAccess` may name. It comes from `capabilities: models` |

A refusal says the limit. A smaller limit stops nothing that is there: a write
that leaves the spec as it was passes, and so does a delete. How many objects a
project may have is not limited here, but in the project's quota, `claimQuota`
(`holos/README.md`, A claim's quota). A preview, its shared data, a `Database` or a `Cache` that does
not fit waits with the reason `NoRoom`, and says which figure is full.

The hosts outside the cluster that a Workload may name in `egress` are on the cluster's
lists, with those of every other kind ([Hosts outside the cluster](outside-hosts.md)).

## Who may write them

The kinds add to the `edit`, `admin` and `view` roles of Kubernetes, so a
project's editors and owners write them and its viewers read them. Only an owner
writes a `PreviewRepository` or a `TemporalNamespace`. Nobody in a project writes a
status.

## Workloads on Agent Substrate

With `provider: "agent-substrate"`, `capabilities-controller` runs each
`Workload` as one actor, `workload-<name>`, in the atespace of its project, with
all of its containers in it. The controller is one Deployment in the namespace
`capabilities`. It has an identity of its own at Substrate, apart from the Holos
API's.

To turn it on:

1. Build and push its image, as the README of `holos-run/capabilities` says.
2. Set `capabilities.controller` in the cluster's pin to the version and the
   digest, and `provider` of `workloads` to `agent-substrate`. The render refuses
   one without the other, and a cluster without Substrate and its shim.

What it changes in each claim that workloads are offered to:

| What | Why |
| --- | --- |
| The controller is an editor of the claim's atespace | to make the actors |
| It may read, make and change the Secrets of the claim's namespace | to give a workload its secrets, and to keep the ones it generates |
| The claim's rule on the shim leaves out `workload-*` and `capability-*` | so that nobody reaches a workload past its sign-in, or the store of the buckets or a search index past the controller |
| A listener, a certificate and a route for `*.<project>.workloads.<ingress domain>` | to give each workload a URL |

The policy `capabilities-actors-deny` on the shim's Gateway refuses the same
names, whoever asks. The Holos API's rule for `site-*` is apart from it, so each can
go without the other.

Take a project off the list only after its workloads are deleted. The controller
then no longer reaches their actors, and a delete of a workload waits.
`Withdrawn` keeps the access for every claim, so what runs keeps running.

**The URL.** A workload with a port gets
`https://<workload>.<project>.workloads.<ingress domain>`, in its `.status.url`.
Any member of the project can open it, after they sign in, and a request wakes the
workload. Anyone else is refused, and wakes nothing. A role on the whole cluster
opens nothing: a platform engineer first takes a role in the project.

- The controller has a gate for this, `capabilities-gate`, with a client of its own
  in Keycloak, a sign-in host, `signin.workloads.<ingress domain>`, and session keys
  in the Secret `capabilities-gate-session-keys`. The static sites have another
  gate, the Holos API's. A sign-in at one is no sign-in at the other, but Keycloak
  asks a person for a password once for both.
- A role that is taken away ends the access within five minutes, the life of an
  access token, also for a WebSocket that is open. A session ends after 12 hours.
- A script or another service cannot sign in. For a webhook or a job, a `Workload`
  names single paths that programs may call (Programs, below).
- The page of a workload may run any script, and a script can set a cookie for the
  whole of `workloads.<ingress domain>`. It cannot read or replace a sign-in of the
  gate, whose cookies are bound to one host. An app must not trust a cookie that it
  did not set.
- A project that was claimed through the console has no part of the zone yet.

**Programs.** A `Workload` can name paths that programs call, such as a webhook of GitHub or a job of
the project. Every other path still takes only people who sign in.

```yaml
spec:
  programPaths:
    - path: /hooks/github
      way: github
      secretKeyRef: {name: github-webhook, key: secret}
    - path: /deploys
      way: token
      issuer: https://token.actions.githubusercontent.com
      subjects: ["repo:my-org/my-repo:ref:refs/heads/main"]
    - path: /jobs/nightly
      way: cluster-token
```

An editor can write this, and it opens nothing by itself. The first of these that fits decides:

| | Says | The path is |
| --- | --- | --- |
| 1 | `capabilities.programPaths.deny` in `clusters.cue`, or an issuer that is not in `issuers` there | closed, whatever an owner approved |
| 2 | `capabilities.programPaths.allow` | open, with no approval |
| 3 | an owner of the project, in the console or with the tool `approve_path` | open |
| 4 | nothing | waiting for an owner. Like a closed one it takes only people who sign in, so a program gets 401 |

- An approval names the app, the path, the way, and the Secret or the issuer with its subjects. A change of
  any of them in the `Workload` waits for a new one. The same is true of an entry of `allow`.
- `.status.programPaths` says for each path whether it is open, and who decided. A change in Git or of an
  approval counts within a minute, also for an app that runs.
- In a production project the field comes with the merge, and the owner's approval is still needed.
- An editor can change the value of the Secret, and the project's `Workload` too. An owner approves which app takes
  programs, and not what the app does.
- `programPaths.addresses` limits who may call a path from outside the cluster to blocks of addresses, such as
  those of [GitHub's webhooks](https://api.github.com/meta). The rules of
  [Who may call a project](project-access.md) hold as well.

A pod or a job of the same project calls a path of the way `cluster-token` inside the cluster, at `http://` and
`.status.connection.host`, with a projected token whose audience is `.status.url`
([Scheduled jobs](../holos/scheduled-jobs/SKILL.md#call-an-app-of-the-project)). A token of another project is refused.

What the gate checks:

| Way | What is checked |
| --- | --- |
| `github`, GitHub's signature | `X-Hub-Signature-256`, over the body alone. The headers and the query are not proven |
| `standard-webhooks`, [Standard Webhooks](https://www.standardwebhooks.com/) | `webhook-signature`, over the ID, the time and the body, and a time at most five minutes off |
| `token`, a token of a listed issuer | signature, issuer, audience, expiry, and a subject that the path names |
| `cluster-token`, a token of the cluster | the same, of a pod of the workload's own project, such as one of its `CronJob` |

- `capabilities.programPaths.issuers` in `clusters.cue` is the list of issuers. An issuer there opens nothing by
  itself. A path has to name the subjects that it takes, since an issuer such as GitHub Actions gives
  anybody a token for any audience. The audience is the workload's URL.
- Every check comes before the wake, so a request that is refused wakes nothing.
- A body is 1 MiB at most (413) and has 10 seconds to come. A path takes 600 requests in a minute, and one
  address may have 20 refused there. More gets 429.
- A webhook that worked is not passed on a second time within ten minutes, by its ID. The gate forgets the IDs
  when it starts again, so an app has to expect repeats.
- A signed webhook goes on when its sender hangs up. GitHub waits for ten seconds.
- The app reads who called in `X-Holos-Program` (`github`, `standard-webhooks`, `token` or `cluster-token`),
  and in `X-Holos-Program-Issuer`, `-Subject`, `-Pod` and `-Delivery`. The gate removes such headers from
  every request that comes in. The app gets neither the secret nor the token.
- Each refusal is a line in the project's log, on a cluster with `victoria-logs`: the service is
  `capabilities-controller`, and the line has the path, the way, the address of the caller, the status and
  the reason, and never the signature, the token or the body.
- The gate reads the secret of a signature from the project's Secret, and keeps it for 30 seconds. It has the
  right to in a project that is claimed in Git and runs workloads, and in no other.

**What runs.** `spec.template` is a standard pod template, as in a Deployment. Agent Substrate runs
part of what a pod can have, so only these fields are allowed:

| Of | Fields |
| --- | --- |
| the pod | `containers`, and `volumes` that are an `image` |
| a container | `name`, `image`, `command`, `args`, `env` with `value` or `secretKeyRef`, `ports`, `readinessProbe` with `httpGet`, `resources` with `limits`, `securityContext` with `runAsUser`, `runAsGroup` and `capabilities`, and `volumeMounts` |

- Any other field is refused by its name, and never ignored: init containers, liveness probes,
  service accounts, placement, access to the host, and Secrets and ConfigMaps as files. The policy
  `capabilities-fields-workloads` does this, from a list that `holos-run/capabilities` makes of the
  kind itself. A cluster sets nothing in it.
- The `limits` of all containers together are the size of the workload, and Agent Substrate holds them
  together. It does not hold a container to its own, so one may use what the others leave. A workload
  that takes more memory than its size is stopped, and says so in `.status.message`.
- At most one container has a port, and it speaks HTTP there. A template has 10 minutes to be ready.
- The controller puts in each `$(NAME)`, and reads each `secretKeyRef`. Agent Substrate does neither.
- An older form has `containers`, `port`, `readiness` and `secrets` in the spec itself. Previews still
  write it. An object uses one form or the other.

**Connections.** A workload reaches what it lists in `connections`, and the controller reads the
object that each one names as its `source`. Beside a template, a connection is a name and that object:

```yaml
connections:
  - name: db
    source: {kind: Cluster, name: orders}
```

The template then has `$(DB_HOST)`, `$(DB_PORT)` and one more for each key of the login, such as
`$(DB_PASSWORD)` and `$(DB_CA_CRT)`. A wrong name is refused, and the message has the right ones.
In the older form the connection says the host, the port and the Secret too.

For the kinds of `capabilities.holos.run` the controller takes the connection from the status of the
object. For a kind of others, such as CloudNativePG's `Cluster`, the platform's map says how to connect
([Say how to connect to it](upstream-kinds.md#say-how-to-connect-to-it)). A connection that says another
host, port or Secret than the object is refused.

**Sleep.** A workload with a port sleeps after five minutes without a request,
and the next request wakes it. While it is awake it keeps awake what it is
connected to. A workload without a port keeps nothing awake, and always runs
unless its creator lets it sleep.

**Logs.** `kubectl logs` has no Pod to read. The controller serves the logs as
an API of the cluster, and the API server checks the person's right to
`workloads/log` in the project first. Whoever may read a project's workloads may
read their logs:

```bash
kubectl get --raw "/apis/logs.capabilities.holos.run/v1alpha1/namespaces/<project>/workloads/<name>/log?container=<container>&tailLines=200"
```

That is the log of a workload that runs. A cluster with `telemetry-reader` also
keeps the lines of one that does not, and the answer for a stopped workload names
the command that reads them (`holos/README.md`, Reading a project's telemetry).
Only a project that the Capability `telemetry` is for may run it.

**Metrics and traces.** On a cluster with `opentelemetry-gateway`, each workload may send
its own to that gateway, and needs no entry in `egress` for it. Agent Substrate puts the
workload's own token on each request, whatever the app sends there, so an app cannot
send as another project. Each container gets the address in the standard variables, so
an app with an OpenTelemetry library sends with no setup:

| Variable | Value |
| --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://opentelemetry-gateway.opentelemetry-collector.svc.cluster.local:4318` |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` |
| `OTEL_SERVICE_NAME` | the workload's name |
| `OTEL_LOGS_EXPORTER` | `none`, since the logs are collected without it |

- A variable that the container sets itself stays. A container that names an endpoint of
  its own gets none of these. One that asks for `grpc` gets port 4317.
- A container that would have more than 32 variables with these gets none of them. It
  can still send.
- A workload that ran before the cluster had the gateway may send at once. It gets the
  variables when its containers start anew, as after a change of its spec.
- The metrics are kept for the project, with those that the platform measures of the
  workload ([Metrics of a project](project-metrics.md)), and shown in its
  [dashboards](project-dashboards.md). The traces are not kept yet.

**When it does not work:**

| What you see | Look at |
| --- | --- |
| A workload has no state | `kubectl -n capabilities logs deploy/capabilities-controller` |
| The URL answers 503, "the sign-in is unavailable" | `kubectl -n capabilities get client.keycloak.holos.run,externalsecret`, then the controller's log |
| The browser finds no certificate or no page for the URL | `kubectl -n istio-ingress get listenerset,certificate workloads-project-<project>` |
| `Failed` | the state's reason and message on the Workload, then its log |
| `kubectl get apiservice v1alpha1.logs.capabilities.holos.run` is not `Available` | the controller's pod, and its Certificate `capabilities-controller-logs`. Until it is back, no log can be read, and a namespace that is deleted waits. |

## Databases and caches in the cluster

With `provider: "in-cluster"`, each `Database` is a PostgreSQL server of its own
and each `Cache` a Valkey server of its own, as an ordinary pod in the namespace
of its project. Neither sleeps. **Neither has a backup**, and the capability's
description says so: use them for data that can be made again, such as a
preview's.

To turn them on:

1. Set `capabilities.postgresql` and `capabilities.valkey` in the cluster's pin
   to the images of the servers.
2. Set `provider` of `databases` and of `caches` to `in-cluster`. The render
   refuses one without the other, and a cluster without
   `capabilities-controller` and KRO. A database also needs CloudNativePG.

`capabilities-controller` writes a `PostgresDatabase` or a `ValkeyCache` of
`data.capabilities.holos.run` beside each object, and copies its state and its
connections back. KRO expands that object into the server, its volume, its
certificate authority and its logins. The names are a prefix and a hash of the
project and the name, such as `db-` and 16 digits. The policy
`kro-capabilities-guard` holds what KRO writes for them.

| Connection | What it may do |
| --- | --- |
| `admin` of a Database | owns the database `app`, and changes its schema. It is not the server's superuser. |
| `writer` of a Database | reads and writes the data in what `admin` makes. It cannot make, change or drop a table. |
| `default` of a Cache | all but the server's own administration |

**Who can reach one.** A workload reaches a server by naming the connection in
its spec, and the controller opens the way for a workload of the same project
alone. A pod of the project's namespace can reach it too, and a pod of any other
namespace is refused. Each server asks for its login, over TLS alone.

**Size.** The size of a Database can grow and cannot shrink. Its size also sets
the most connections that its workloads may have, all together: 100, and 10 more
for each GiB over 10, up to 500. `.status.maxConnections`
shows the number, and so does `kubectl get -o wide`. A change of the size, or of a cache's memory, restarts the server. A
cache keeps what is in it over a restart, but for the last second. When it is
full it refuses a write, and removes nothing by itself, since it is a queue too.

**A delete removes the data**, with the volume. The delete waits until the server
is gone.

**When it does not work:**

| What you see | Look at |
| --- | --- |
| A database or a cache has no state | `kubectl -n capabilities logs deploy/capabilities-controller` |
| It stays in `Creating`, or is `Failed` | the state's message, then `kubectl -n <project> describe postgresdatabases,valkeycaches` |
| KRO may not write a child | the message names the policy. `kro-capabilities-guard` takes the children of the two definitions alone. |
| A new version of PostgreSQL is needed | A new major version does not move the databases that are there. Do not change it while there is one. |

## Buckets in the cluster

With `provider: "in-cluster"`, all the buckets of a project are in one store, a
RustFS that `capabilities-controller` runs as the actor `capability-buckets` in
the project's atespace. The first `Bucket` makes the store, and it goes with the
last one. **There is no backup**, and the capability's description says so.

To turn them on, set `capabilities.rustfs` in the cluster's pin to the image, and
`provider` of `buckets` to `in-cluster`. The render refuses one without the
other, and a cluster without `capabilities-controller`. `limits.bucketStore.size`
is the room of a store. Each project with a bucket then takes that much memory of
the workers, and 512Mi more, while its store is awake.

**Who can reach one.** Each bucket has a user of its own and an address of its own
inside the cluster. A workload reaches it by naming the connection in its spec. The
controller lets a workload with that connection through to that bucket alone, and
the store asks for the login of the bucket's user. There is no public address, and
a pod of the project cannot reach a bucket. The project gets no key of the store
itself: that one is the Secret `bucket-store-<project>` in the namespace
`capabilities`.

**Sleep, and what a fault costs.** The store sleeps when nobody uses it for five
minutes, and the next request wakes it. The files are saved at that moment. When
RustFS ends, it starts again by itself in a few seconds, and nothing is lost. If the
store crashes while it is awake, it goes back to what was saved last, and each of
its buckets has the condition `DataLost` with the time.

**When a sleep is safe.** This holds for the search indexes too. A sleep first saves
on the node. Substrate then stores the copy, which begins 2 seconds later
(`--snapshot-upload-delay` of `atelet`, `components/substrate/substrate.cue`) and
takes from under a second to about 20 seconds. A request in that time waits until the
copy is stored, for at most 30 seconds, and then wakes the store. So a crash after a
wake never loses what the sleep saved. Two faults still do: the loss of the node before
the copy is stored, and an object store that takes no copy for those 30 seconds,
when the store crashes after it was woken without one. The controller logs `wake an
actor whose last sleep is not stored yet` then.

The Holos API has buckets of its own, with another store, the actor `rustfs`. A
project may have both.

**When it does not work:**

| What you see | Look at |
| --- | --- |
| A bucket has no state | `kubectl -n capabilities logs deploy/capabilities-controller` |
| `Creating`, `StoreStarting` | the message, then whether Substrate's workers have room for the store |
| `Failed`, `StoreCrashed` | the store crashed twice in ten minutes. It is tried again by itself |
| `Failed`, `StoreKeyMissing` | the Secret `bucket-store-<project>` is gone. No new key opens the store: delete all the buckets of the project and make them again, without their files |

## Search indexes in the cluster

With `provider: "in-cluster"`, each `SearchIndex` is an OpenSearch of its own with
one node, which `capabilities-controller` runs as the actor
`capability-search-<name>` in the project's atespace. **There is no backup**, and
the capability's description says so.

To turn them on, set `capabilities.opensearch` in the cluster's pin to the image,
and `provider` of `search-indexes` to `in-cluster`. The render refuses one without
the other, and a cluster without `capabilities-controller`. Each takes its size
and 4Gi more of the workers' memory while it is awake, so the largest size that a
cluster allows (`limits.searchIndex.size`) must fit one worker with that. The
workers must run gVisor.

**Who can reach one.** A workload that names one of its two connections, and nobody
else. `admin` makes the indexes. `writer` reads and writes the documents of the
indexes with the prefix, and can see the names and the mappings of the others.
Neither can add a login or change a password. Both logins are in the Secret
`search-index.<project>.<name>` in the namespace `capabilities`, and the project
has copies.

**Sleep, and what a fault costs.** It stays awake while people use a workload that
uses it, and sleeps after five minutes without that. The next request of any
workload wakes it where it was. The documents are saved when it goes to sleep.
When OpenSearch ends, as when its memory runs out, it starts again by itself and
nothing is lost. When it gives no answer for three minutes all the same, the
controller starts it again. If its sandbox crashes, it goes back to what was saved
last, and the object has the condition `DataLost` with the time.

**When it does not work:**

| What you see | Look at |
| --- | --- |
| `Creating`, `Starting` | the message, then whether Substrate's workers have room. A first start takes some minutes, and two start at a time |
| `Failed`, `Crashed` | it crashed twice in ten minutes. It is tried again by itself. Its documents may need a larger size |
| `Failed`, `LoginsMissing` | the Secret `search-index.<project>.<name>` is gone. No new login opens it: delete the search index and make it again, without its documents |

## Models through a gateway

With `provider: "agentgateway"`, an app of a project uses a model and never has a
key. The platform team holds the key. The app has a placeholder in its place, and
sends its requests to the model gateway, the component `agentgateway`. The gateway
is [agentgateway](https://agentgateway.dev), one pod in a namespace of its own,
apart from the gateway that Agent Substrate runs.

**To turn it on:**

1. Put the provider's key in the platform's secrets, as the Secret
   `anthropic-api-key` with the key `ANTHROPIC_API_KEY`. The Holos API and kagent
   use the same one.
2. Set `agentgateway` in the cluster's pin, and name the component `agentgateway`.
3. Set `provider` of `model-access` to `agentgateway`, and list who may use what:

```cue
capabilities: models: {
	providers: anthropic: projects: "my-project": ["claude-haiku-5-5"]
	limits: {
		requestsPerMinute: 60
		tokensPerMinute:   200000
	}
	budgets: default: 10
}
```

The render refuses one of the three without the others. A project must be here and
in `offered`. One that is only in `offered` can make a `ModelAccess`, which is then
`Failed`, with the reason.

**How a request goes.**

| Step | What happens |
| --- | --- |
| 1 | The app sends its request to the address in the Secret of its `ModelAccess`, with the placeholder as its key |
| 2 | Agent Substrate's egress gateway puts the actor's token on it, for this gateway alone and for five minutes. An app cannot write that header itself |
| 3 | The model gateway checks the token: Substrate signed it, for this gateway, for an actor. The project comes from the token |
| 4 | It checks the project, the model and the path against Git, refuses what it cannot read, masks numbers, takes the token, the cookies and the placeholder off, and puts the key on |

The mesh lets Agent Substrate's egress gateway alone reach the model gateway, so a pod
cannot. An app can call `/v1/messages` and `/v1/models`. The rest of the provider's
API, such as files and batches, belongs to the whole account, and is refused.
`/v1/messages/count_tokens` is refused too, since it sends the whole prompt and the
gateway does not mask it.

**An agent of kagent** uses the same gateway, without a `ModelAccess`. A project that is
in `offered` for `model-access` may write kagent's own `ModelConfig`, and the rules in
`holos/components/modelconfigs.cue` let it say only this:

| Field | What it may say |
| --- | --- |
| `provider` | `Anthropic`, the one format that the gateway serves |
| `anthropic.baseUrl` | the gateway's address |
| `actorJwt.audiences` | the gateway's host and `kagent-agent-info`, which is kagent's own service, and both |
| `actorJwt.expirationSeconds` | up to 900 |
| `model`, `stream`, and the numbers that tune a call | anything. The gateway decides which models the project may use |

Every other field is refused, and the refusal says what to write instead: a key or a
Secret, the token of a person, headers, TLS settings, and use by other projects. The
rules hold for kagent's page too, and for the Holos API's Claude kinds. A `ModelConfig`
from before the rules keeps working until someone changes it.

Substrate puts the agent's token in `x-api-key`, where the provider's client has its key.
The gateway reads it there, and puts the real key in its place. The agent never has
either one.

`ModelConfigs.formats` lists the formats. To add one, first let the gateway serve and
mask it, and give its provider that `format` (`AgentGateway.providers`). Then add an
entry: kagent's name for the provider, and the field that has the address.

List the model that the `ModelConfig` names for the project. kagent's Claude harness calls
no other one, also not for its helpers.

**What is masked.** Before a prompt goes to the provider, the gateway takes these
numbers out, for every project. No project can turn it off.

| Kind | What is found |
| --- | --- |
| `card` | a card number of 13 to 17 digits that passes the check digit, and one with dots, or after a word such as `card` |
| `ssn` | a social security number with its dashes, and nine digits after `ssn`, `itin` or `social security` |
| `iban` | an IBAN in capital letters, whole or in groups |
| `account` | 8 to 17 digits after a word such as `account`, `acct`, `routing` or `aba` |

The model sees `<CREDIT_CARD>` or `<masked>` in its place. The word before the number
goes with it. The system prompt, the messages, and the results and the arguments of
tools are read.

A bank has numbers of its own. Give each a name and a regular expression. The whole
match is masked, for every project of the cluster:

```cue
capabilities: models: masks: "member-number": #"\bMBR-\d{6}\b"#
```

The log's field `holos.masked` names the kinds that were masked in a call, such as
`card,ssn`, and never the text. The metric `agentgateway_guardrail_checks_total` with
`action="mask"` counts them for all projects together.

Patterns do not find everything:

- A number with no word beside it, when it is not a card, an IBAN or a social security
  number with dashes. A number in words, or in an image or a PDF where they are allowed.
- In the arguments of a tool, a number in a list, or as a key.
- In the description of a tool, or a schema for the answer, a card number without spaces and without the word
  `card`, and a bank's own kinds. What is masked there is not in the log.
- What the model answers. An answer is not masked.

They also mask some numbers that are not secret. Of numbers made at random, about 5% of
those with 13 to 17 digits pass as a card, 10% of those with 16, and 9% of times in
microseconds.

**What is refused.** The masks read text alone. So the gateway lets through text, thinking,
the calls of an app's own tools, results of tools that are text, and the summary of a long
conversation. It refuses the rest
with the status 400, and an error that says what it found and whom to ask. Two settings
let a project send more. Both are off:

| Setting | What it lets through |
| --- | --- |
| `files` | images, PDFs and other files, also in the result of a tool, search results, and quotes from a file |
| `providerTools` | tools that the model provider runs, such as its web search, web fetch and code execution, MCP servers that a request names, and the text that these found |

```cue
capabilities: models: unread: "my-project": files: true
```

Think of the bank's data before you set one:

- **With `files`, a number in an image or a PDF reaches the provider.** No check reads it.
- **With `providerTools`, the provider reaches the internet for the project.** No list of
  hosts of the bank holds there. A model that was misled can put what it knows into an
  address that it opens.
- An image or a PDF by a link needs both, since the provider opens the link. So does one
  that a tool of the provider found, and a file for its code execution.

A project that may use no model cannot have a setting: the render refuses it. A tool that
the app runs itself needs none, also one that the provider describes, such as `bash`,
`text_editor` or `computer`. The screenshots of `computer` are images, and need `files`.

The rules list what passes, by name, and not what is refused. So a field, a kind of content
or a tool with a new name that the provider adds later is refused until someone adds it to
`holos/components/modelreads.cue`. A new version of a tool that is in the list passes. The field `fallbacks` is left out on purpose: it names
models that the project may not use. A rule that cannot be worked out refuses.

The log's field `holos.refused` has the reason of a refused call: `files`,
`provider-tools`, or `unknown` for what the gateway does not know. Look for `unknown` after
an app moves to a new version of the provider's library:

```bash
kubectl -n agentgateway logs deploy/agentgateway --since 24h | grep '"holos.refused":"unknown"'
```

**The limits** are for one project in one minute, of all its models together, and are
the same for every project. A request over one gets 429. The tokens of an answer are
counted after it, so one long answer can go over. The gateway counts in its memory:
it is one pod, and a restart starts the counts again.

**The budget** is what one project may spend on models in a day, in dollars, of all its
apps and agents together. It holds on a cluster that names the component `model-budgets`.
A day starts at midnight UTC. Without a setting it is 10 dollars. A project can have an
amount of its own:

```cue
capabilities: models: budgets: {
	default: 10
	projects: "my-project": 25.50
}
```

A change needs no restart, and holds within two minutes of the sync. The count of the day
stays, so a project whose budget was spent goes on at once with the higher one.

The gateway asks before a call whether anything is left, and adds the cost after the
answer. When nothing is left, the call gets 429, with an error that names the project and
its budget, and says when the next day starts and whom to ask. The header
`x-should-retry: false` tells the provider's library not to wait for it. Another project is
not held back. An answer has what was left before the call, in dollars, in the header
`x-holos-budget-left`.

**A share of the budget** holds one app or agent of a project to a part of it. An owner of
the project sets it in the console, in the part **Model budget** of the project's page, or
asks their assistant to, with the tool `change_model_shares` of the organization's
connector. Nobody else can. The project's editors and viewers see it. You set the budget,
and they split it:

- The budget always wins. A share above it does nothing.
- A share is a limit, and keeps nothing for the app. The shares of a project may add up to
  more than its budget, and the console says so when they do.
- An app without a share is held by the budget alone. The same is true of a call whose app
  the gateway does not know, which `caller-lookup` says below.
- A share of an app that does not exist waits for it. It is by the name, so an app that is
  made again under the name has it, with what it has spent today.
- The count of an app starts when it gets a share. What it spent before on that day does not
  count against the share.
- When a share is spent, that app gets 429 until midnight UTC, and the others go on. The
  error says that it is the share, how much it is, and that an owner of the project can
  raise it. When both are spent, the error is about the budget.
- `x-holos-budget-left` has the least of what is left of the budget and of the share.

The shares are in the annotation `holos.run/model-shares` of the project's namespace
([The platform broker](platform-broker.md#the-shares-of-a-model-budget)).
`capabilities-controller` joins them with the budgets, and writes both to the ConfigMap
`model-budgets-written`, which the counts read. Do not edit it: the controller writes it
again within a minute. A change of a share holds within two minutes. An entry that the
controller cannot read is left out, and its log says so. To see what holds now:

```bash
kubectl -n model-budgets get configmap model-budgets-written -o jsonpath='{.data.budgets\.yaml}'
```

Know this about the amounts:

- They come from the provider's list prices, and are no invoice. A discount is not in them.
- Calls that are on their way when a budget runs out are finished, and so it can go over by
  what those cost.
- The unit is a thousandth of a cent, and each call is rounded up to one.
- A call that the client or the provider ends early counts what the provider had said by
  then.

Every model needs a price, or its calls would cost nothing. The render refuses one that has
none. For a new model, add its list prices, in dollars for a million tokens, until a
version of the gateway has them:

```cue
capabilities: models: prices: anthropic: "claude-new-1": {
	input:        3
	output:       15
	cacheRead:    0.3
	cacheWrite:   3.75
	cacheWrite1h: 6
}
```

A first price or a changed one restarts the gateway.

What each project has spent today, in thousandths of a cent:

```bash
kubectl -n model-budgets exec model-budgets-0 -c store -- sh -c \
  'for K in $(valkey-cli keys "models_*"); do echo "$K $(valkey-cli get "$K")"; done'
```

The counts are on a volume, and last through a restart. **When the counts do not work, calls
go on**, and the limits for a minute alone hold them. The log's field `holos.budget` says it
for each call: `counted`, `spent` for a refused one, or `not counted`. The alert
`ModelBudgetsDoNotCount` fires after ten minutes of it. The service's log has the reason:

```bash
kubectl -n agentgateway logs deploy/agentgateway --since 1h | grep '"holos.budget":"not counted"'
kubectl -n model-budgets logs model-budgets-0 -c budgets --since 1h
```

To take a new version, push the image from a clone of holos-run/capabilities with
`TARGET=model-budgets`, and set `modelBudgets` in the cluster's pins to its tag and digest.

**Who used how much.** The gateway counts the requests and the tokens of each project
since it started:

```bash
kubectl -n agentgateway port-forward deploy/agentgateway 15020 &
curl -s localhost:15020/metrics | grep -E '^agentgateway_gen_ai_client_token_usage_sum'
```

The label `holos_project` is the project, `client_service_name` is the workload or the
kagent agent, and `gen_ai_token_type` says input or output. Its log has a line for each
request, with the project (`holos.project`), the workload or the agent
(`client.service.name`), its actor on Agent Substrate
(`ate.actor.name`), the model and the tokens. The text of a prompt or of an answer is
not in it. For a call that failed it has the `reason` and not the whole error, which
can quote the prompt:

```bash
kubectl -n agentgateway logs deploy/agentgateway --since 1h | grep gen_ai
```

**The name of the caller** is not in every token. kagent runs each session of an agent as
an actor of its own, and the actor's name of a workload with a long name is cut. On a
cluster that names the component `caller-lookup`, the gateway asks that service, which
asks kagent, or lists the project's workloads. It remembers the name while the token is
valid. The first call of a session waits for it, 1.5 seconds at most. After a fault, the
session's calls do not wait again for 10 seconds.

Without an answer the call goes on, and the name is empty. So an empty name can be a
fault of the lookup, and is no proof that an agent did not call. The alert
`CallersHaveNoName` fires when a tenth of the lookups fail. The service's log has the
reason of each caller without a name. When the gateway cannot reach the service, only
the gateway's log says so:

```bash
kubectl -n caller-lookup logs deploy/caller-lookup --since 1h
kubectl -n agentgateway logs deploy/agentgateway --since 1h | grep ext_authz
```

A workload with a cut name has its whole name here, and the cut one in its own records.
Join the two by `ate.actor.name`.

To take a new version, push the image from a clone of holos-run/capabilities with
`TARGET=caller-lookup`, and set `callerLookup` in the cluster's pins to its tag and
digest.

A workload and an agent of one name are one in these records. To give another shared
service the names, add its ServiceAccount to `CallerLookup.callers`
(`holos/components/caller-lookup.cue`). It speaks Envoy's external authorization, and
its answer has `name`, `kind` and `project`.

**A new key** needs no restart. Change the platform's Secret. The gateway has it
within an hour and a few minutes, so keep the old key good until then. A change to the
projects, the models or the limits needs no restart either.

**What it does not do.** A provider can run tools on its own servers, such as a web
search or a web fetch, when a request asks for them. Those reach the internet from the
provider and not from the workload, so the hosts that a workload may reach do not limit
them. The app's data goes to the provider, as with any use of a model.

**A new version** changes the image that holds the keys. Before you pin one, run the
gateway with the rendered configuration through its refusals. This needs Docker. Also add the
version to `ModelBudgets.priced`, with the models in `catalog/model-catalog.json` of its
source:

```bash
RENDERTEST_AGENTGATEWAY=1 go test ./holos/rendertest -run TestAgentGatewayRefusals
```

**When it does not work:**

| What you see | Look at |
| --- | --- |
| `Failed`, `ProviderNotOffered` or `ProjectNotAllowed` | `capabilities: models` of the cluster |
| An agent does not answer | the gateway's log, by `holos.project` and the status: 401 for a wrong audience, 403 or 404 for a model that is not listed, 400 for an image or a tool of the provider |
| The app gets 401 | the workload does not name the connection in its spec, or it uses another address |
| The app gets 403 | the project is not listed for the model, or the path is not one of the two |
| The app gets 400, and the error names an image, a file, a tool or a field | What is refused, above. `holos.refused` in the gateway's log has the reason |
| The model answers that a number is missing | `holos.masked` in the gateway's log. The number was masked |
| An agent's calls have no `client.service.name` | `caller-lookup`, above. A session of another audience than `kagent-agent-info` has no name |
| The app gets 404 | no project of the cluster has the model |
| The app gets 429, and the error names a budget | The budget, above. Raise it in Git, or wait until midnight UTC |
| The app gets 429, and the error names a share | A share of the budget, above. An owner of the project raises it in the console |
| `model-budgets-0` waits for a volume | The ConfigMap `model-budgets-written` is not there. The log of `capabilities-controller` says why |
| The app gets another 429 | a limit for a minute, here (`rate limit exceeded`) or at the provider |
| The render refuses a model with a list of others | the model has no price. See `prices`, above |
| The gateway does not start | its log. It needs the keys of Substrate's issuer, and the Secret `agentgateway-keys` |

## Temporal namespaces

With `provider: "temporal"`, an owner of a project makes its namespace on the cluster's
[Temporal](https://docs.temporal.io) with a `TemporalNamespace`, and no change in Git by
the platform team:

```yaml
apiVersion: capabilities.holos.run/v1alpha1
kind: TemporalNamespace
metadata:
  name: my-project
  namespace: my-project
spec:
  retention: 7d
  searchAttributes:
    - {name: CustomerId, type: Keyword}
```

A project has one, named for the project. It does not choose the server: it is on the
test instance, `temporal-test`. The object works the same in a project that is claimed in
Git and in one that is claimed in the console, and an owner may keep it in Git
([Keep a project's resources in git](project-git.md)).

**To turn it on**, set `capabilities.temporal` and `capabilities.temporalWorkers` in the
cluster's pin to the images of `capabilities-temporal` and `capabilities-temporal-workers`,
and `provider` of `temporal` to `temporal`. The render refuses one without the others. It also refuses a cluster without `temporal-test`, the system instance
of Temporal, Temporal's worker controller or `capabilities-projects`.

**What the project gets:**

| What | Name | For |
| --- | --- | --- |
| The Temporal namespace | the project's | its workflows and their history |
| Roles on it | | owners and editors `write`, viewers `read`. Nobody has `admin`, which could delete the namespace past the object |
| `ServiceAccount` | `temporal-worker` | the workers. A pod with it mounts a projected token for the audience in the status |
| `Connection` | `temporal` | the project's [workers](#workers) |
| `Secret` | `temporal-worker-token` | the `Connection`, which reads a token only from a Secret. The program renews the token |

The status says where to connect, inside the cluster and from outside it.

**The program** is `capabilities-temporal`. It calls the server's internal frontend, which
asks for no token and lets its callers do everything. So it is a program apart, in a
namespace that nobody reaches, and the mesh lets it alone in there beside the server's
own. Its rights in a project come with the capability's
[kit](project-kits.md), and it has none in another.

**A delete** takes the workflows and their history away for good. The server first
refuses each new workflow. The object then stays until no workflow is open, and
`.status.message` says how many are. The schedules go too, and are not counted. When the
whole project is deleted, nothing waits: its workers and its people's roles go at the same
time, so nobody could end a workflow. Deleting the object is the only way to delete
the namespace.

**While the program does not run**, all that is there works on, but the token in the
Secret, which lives four hours, is not renewed. A worker's own token is not the program's.

| What you see | Look at |
| --- | --- |
| No state | `kubectl -n capabilities-temporal logs deploy/capabilities-temporal` |
| `Creating`, `Retrying` | the message. The program tries again by itself. When it says `forbidden`, the kit is not there yet: `kubectl -n capabilities-projects logs deploy/capabilities-projects` |
| `Creating`, `WaitingForRoles` | `kubectl get groupattributes.keycloak.holos.run -n my-project` |
| `Failed`, `NamespaceTaken` | the server has a namespace of that name that was made for another object. Read its history before you delete it |
| `Failed`, `NameTaken` | somebody else made an object with a name of the table above. Delete it, and the program makes its own |
| `Failed`, `SearchAttributeDiffers` | an attribute is there with another type. Temporal cannot change it: use another name |

### Workers

A project's owners and editors run its workers with `WorkerDeployment`
(`temporal.io/v1alpha1`), a kind of Temporal's own. They write it with `kubectl` or keep it
in Git. Each change of its pod template starts a new version beside the old one. New runs
go to it, and the runs that are open finish on the old one, whose pods then go. The
instructions of the capability have a whole worker in Go.

In a project that is claimed in the console, only an owner writes a `WorkerDeployment` with
`kubectl`, as with each kind that such a project may keep in Git. The refusal of an editor
begins with `pairing:`. In a project that is claimed in Git, an editor may write it too.

**What a project may write** is in
`holos/components/temporal-worker-controller/projects.cue`, and the refusal names the field:

- `connectionRef.name` is `temporal`, `temporalNamespace` is the project's name, and
  `serviceAccountName` is `temporal-worker`.
- The pods meet the restricted Pod Security Standard: no root, no more rights, `drop: [ALL]`,
  the seccomp profile `RuntimeDefault`, and nothing of the node.
- Each container has requests for CPU and memory, and a memory limit.
- At most 10 replicas. The project's quota counts the pods.

A project may not write a `Connection`, which says where a worker dials and with which
token, nor a `WorkerResourceTemplate`.

**The program** is `capabilities-temporal-workers`. It is Temporal's own worker controller,
which runs once for each project with the capability, and watches that project alone. Its
rights come with the capability's [kit](project-kits.md), and the one Secret that it may read
there is `temporal-worker-token`. The kit also writes the list of the projects, the
ConfigMap `temporal-projects` in the program's namespace. The component
`temporal-worker-controller`, with the same controller of Temporal, serves the platform's own
workers alone.

**A worker signs in with its pod's own token**, which its pod mounts for the audience in
`.status.audience` of the `TemporalNamespace`. The controller also puts `TEMPORAL_API_KEY` in
the pod, which is read once and expires, so a worker must not use it.

**While the program does not run**, the workers go on, and a change waits.

| What you see | Look at |
| --- | --- |
| No pods | `kubectl -n my-project describe workerdeployments.temporal.io`, then `kubectl -n capabilities-temporal-workers logs deploy/capabilities-temporal-workers` |
| `ConnectionHealthy` is false | the `TemporalNamespace`: it has to be `Ready` |
| Pods run, and the version does not become the current one | the log of a pod. A worker that cannot sign in polls nothing |
| It stays `Terminating` | up to 5 minutes are normal: Temporal keeps a version until its last poll is that old. When the `TemporalNamespace` is gone, it goes at once |

### Apps that start workflows

An app in a [`Workload`](#workloads-on-agent-substrate) starts and signals workflows of its
project. It names the `TemporalNamespace` in `connections`, by its name:

```yaml
connections:
  - {name: temporal, source: {kind: TemporalNamespace, name: my-project}}
```

- **The app holds no login.** Substrate's egress gateway puts the app's own token on each call, over
  what the app sends in `Authorization`. The template takes the address with `$(TEMPORAL_HOST)` and
  `$(TEMPORAL_PORT)`, and the app dials it with no TLS, which the mesh adds.
- **That address is the only way that opens.** An app that names no `TemporalNamespace` does
  not even find the server's name.
- **Temporal takes the token in the project's namespace alone.** The app has the role `write` there. To
  Temporal that includes what a worker may do, but an app sleeps, so run the workers with
  `WorkerDeployment`.
- **Temporal records the app** as `actor/<project>/workload-<name>`: in the history of each workflow that
  it starts or signals, and in the server's log. The log has each call that changes something and each
  refused one, by an app, a worker or a person, a person by the ID of their account:

  ```bash
  kubectl -n temporal-test logs deploy/temporal-test-frontend | jq -cR 'fromjson? | select(.msg == "audit")'
  ```

How to connect comes from the entry of `TemporalNamespace` in the platform's map
([Say how to connect to it](upstream-kinds.md#say-how-to-connect-to-it)).

| What you see | Look at |
| --- | --- |
| The `Workload` waits, `WaitingForConnection` | the `TemporalNamespace`: it has to be `Ready` |
| `Request unauthorized` | the namespace that the app names. It has to be the project's |
| The worker says that it cannot decode the input | the key. The app has to encrypt as the worker does |

## Previews of pull requests

With `provider: "temporal"`, `capabilities-worker` makes a running copy of an app
for each pull request of the repositories under `capabilities: previews`, and of those
that an owner of a project connected.
[Connect a repository](pull-request-preview-sources.md) is the page for the
platform team, and [Write a recipe](pull-request-previews.md) the one for the
people who work on the app.

## Update the version

1. Where the controller, the worker, `capabilities-repositories`, `capabilities-temporal`
   or `capabilities-temporal-workers` changes too, push its image and set its pin.
2. Copy the new commit's `config/` into the site directory with
   `cue/components/capabilities/vendor.sh <capabilities clone> <commit>`.
3. Set `capabilities.config` in the cluster's pin to the commit.
4. Render the site with `render/render-site --distro <this checkout>`, and
   merge the two pull requests together.

## Check it

`capability-lab` is the project on marina to try them in.

```bash
kubectl get capabilities.api.holos.run -n holos-api
```

Each is `True` in the columns READY and ENFORCED. Then make a database in the
project, and in a project that it is not offered to:

```bash
kubectl create --dry-run=server -f - <<EOF
apiVersion: capabilities.holos.run/v1alpha1
kind: Database
metadata:
  name: check
  namespace: capability-lab
spec:
  version: "18"
  size: 1Gi
EOF
```

The first is accepted. The second is refused, with the reason. A size over the
limit is refused too. Without `--dry-run=server`, the first is `Ready` in about a
minute, with its connections in `.status.connections`.
