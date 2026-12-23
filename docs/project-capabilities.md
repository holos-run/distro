---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Capabilities that a project uses with an object

This page is for a platform owner. It says how a cluster offers a project a
workload, a database, a cache, a bucket, a search index, the use of a model or
a preview of a pull request, who may use each, and how to limit them. It is
part of the Capabilities_And_Controls planning project.

A project asks for one with an object of the group `capabilities.holos.run` in
its own namespace, with `kubectl` or in Git, and reads the result from the
object's status. No object names what makes it real. That is the provider,
which the platform owner picks here.

**All but model access have a provider**, on marina, in `capability-lab` alone ([Workloads on Agent Substrate](#workloads-on-agent-substrate),
[Databases and caches in the cluster](#databases-and-caches-in-the-cluster),
[Buckets in the cluster](#buckets-in-the-cluster),
[Search indexes in the cluster](#search-indexes-in-the-cluster),
[Previews of pull requests](#previews-of-pull-requests)). A
`ModelAccess` is checked and kept, and stays without a state.

| Capability | Kind | Short name |
| --- | --- | --- |
| `workloads` | `Workload` | `hwl` |
| `databases` | `Database` | `hdb` |
| `caches` | `Cache` | `hcache` |
| `buckets` | `Bucket` | `hbucket` |
| `search-indexes` | `SearchIndex` | `hsearch` |
| `model-access` | `ModelAccess` | `hmodel` |
| `pull-request-previews` | `Preview` | `hpreview` |

Say the group in full in a script, such as `databases.capabilities.holos.run`:
CloudNativePG has `databases` too, and the Holos API has `buckets`.
`PreviewSource` is a kind of the platform team's own. It connects a repository
to a project, and no project role may write it.

## Where things are

| What | Where |
| --- | --- |
| Who may use each, whom to ask, the provider, and the limits | `capabilities` of the cluster in `holos/clusters.cue` (`#ProjectCapabilities`) |
| The version, and the switch | `capabilities` in `holos/pins/<cluster>.cue` |
| The shape that other components read | `Capabilities` in `holos/components/capabilities.cue` |
| The kinds, the roles, the rules and each definition | the private `holos-run/capabilities`, vendored in the site directory's `cue/components/capabilities/` ([A site's own component](sites.md)) |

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

## Limits

`capabilities: limits` are the most that one object may ask for. They hold for
everyone who writes one, a controller and Argo CD too.

| Limit | What it holds |
| --- | --- |
| `workload.containers`, `cpu`, `memory` | the containers of one Workload, and their CPU and memory together |
| `workload.imagePrefixes` | the starts of the images that a Workload may run. With none, it runs none |
| `workload.hosts` | the hosts outside the cluster that it may reach |
| `database.size`, `searchIndex.size`, `cache.memory` | one object's storage or memory. A search index holds its storage in memory, and takes 4Gi more |
| `bucketStore.size` | all the buckets of one project together. A write to a full store fails |
| `modelAccess.modelProviders` | the model providers that a project may use |

A refusal says the limit. A smaller limit stops nothing that is there: a write
that leaves the spec as it was passes, and so does a delete. How many objects a
project may have is not limited here.

## Who may write them

The kinds add to the `edit`, `admin` and `view` roles of Kubernetes, so a
project's editors and owners write them and its viewers read them. Nobody in a
project writes a status.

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
names, whoever asks. The Holos API's rule for `stack-*`, `layer-*` and `site-*`
is apart from it, so each can go without the other.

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
- A script or another service cannot sign in, so the URL is no address for a webhook
  or an API's clients.
- The page of a workload may run any script, and a script can set a cookie for the
  whole of `workloads.<ingress domain>`. It cannot read or replace a sign-in of the
  gate, whose cookies are bound to one host. An app must not trust a cookie that it
  did not set.
- A project that was claimed through the console has no part of the zone yet.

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
minutes, and the next request wakes it. The files are saved at that moment. If the
store crashes while it is awake, it goes back to what was saved last, and each of
its buckets has the condition `DataLost` with the time.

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

## Previews of pull requests

With `provider: "temporal"`, `capabilities-worker` makes a running copy of an app
for each pull request of the repositories under `capabilities: previews`.
[Connect a repository](pull-request-preview-sources.md) is the page for the
platform team, and [Write a recipe](pull-request-previews.md) the one for the
people who work on the app.

## Update the version

1. Where the controller or the worker changes too, push its image and set its pin.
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
