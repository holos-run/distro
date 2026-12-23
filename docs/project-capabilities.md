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

**No cluster has a provider yet.** An object is checked and kept, and stays
without a state.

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
| `database.size`, `searchIndex.size`, `cache.memory` | one object's storage or memory |
| `modelAccess.modelProviders` | the model providers that a project may use |

A refusal says the limit. A smaller limit stops nothing that is there: a write
that leaves the spec as it was passes, and so does a delete. How many objects a
project may have is not limited here.

## Who may write them

The kinds add to the `edit`, `admin` and `view` roles of Kubernetes, so a
project's editors and owners write them and its viewers read them. Nobody in a
project writes a status.

## Update the version

1. Copy the new commit's `config/` into the site directory with
   `cue/components/capabilities/vendor.sh <capabilities clone> <commit>`.
2. Set `capabilities.config` in the cluster's pin to the commit.
3. Render the site with `render/render-site --distro <this checkout>`, and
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

The first is made. The second is refused, with the reason. A size over the
limit is refused too.
