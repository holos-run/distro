---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Hand an upstream kind to projects

This page is for a platform engineer. It says how to let projects use a kind that
another project wrote, such as CloudNativePG's `Cluster`, with limits on what they
may write in it.

A project gets the upstream object itself, in its own namespace. The platform does not
put a kind of its own in front of it, so a project reads upstream's documentation and
uses all that the platform allows. But an upstream kind was not written for many teams on one
cluster. A field of it can name another namespace, a node, an image or an address. So
each kind that a project may write comes with rules.

## The parts

| Part | What it does | Where |
| --- | --- | --- |
| The `Capability` | Says who may use the kind, and tells people how | `capabilities` of `providers: holosAPI` in `holos/clusters.cue` |
| `#CapabilityAdmission` | Holds a project that may not use the capability | `holos/components/capability-admission.cue` |
| `rules`, of the shape `#KindRules` | Say what a project may write in the kind | `holos/components/kind-rules.cue` |
| The project roles | Let owners and editors write the kind, and viewers read it | The same `#CapabilityAdmission`, for each kind with rules |
| The Git lists | Let a project keep the object in its repository | `#ProjectKinds` in `holos/manifests.cue`, and `Contracts` or `GitKinds` |

The rules of a kind are a `ValidatingAdmissionPolicy` of their own, named
`capability-<capability>-<resource>.<group>`. The API server asks it at each write in a
project's namespace, by a person, an agent, Argo CD or a controller. It does not read the
`Capability`, so the rules hold also when that is gone.

A kind that names a host outside the cluster also goes on the cluster's lists
([Hosts outside the cluster](outside-hosts.md)).

CloudNativePG's `Cluster` and `DatabaseRole` are handed over this way, as the capability `postgres`:
`holos/components/cloudnative-pg/postgres.cue` has the rules, `holos/postgres.cue` the words, and marina offers it. Read them as a
whole example. kagent's `Agent`, `AgentTemplate` and `Harness` are the capability `agents`:
`holos/components/kagent/agents.cue` has their rules. A project may not write kagent's `ModelProviderConfig` and
`SandboxTemplate`, and `refused_kinds.cue` beside it is how a refusal says what to use instead.

Temporal's `WorkerDeployment` is handed over too, as a second kind of the capability `temporal`.
`holos/components/temporal-worker-controller/projects.cue` has its rules. Its pod template is held to the
restricted Pod Security Standard by `#Restricted` of the package `holos/podrules`. Use it for each kind that takes a
pod template. The capability's own kind is the
platform's, so its admission rule and its words are elsewhere (`Capabilities.handover`,
`holos/components/capabilities-temporal.cue`).

Kubernetes' own `CronJob` is the capability `scheduled-jobs`. No component installs the kind, so its rules are beside
the labels, in `holos/components/provides-labels/scheduled-jobs.cue` ([A kind of Kubernetes
itself](#a-kind-of-kubernetes-itself)).

Istio's `AuthorizationPolicy` is the capability `access-rules`, for a project's owners alone (`editors: false`). Its rules are in
`holos/components/ingress-gateway/access-rules.cue`. The platform writes the same kind in each project, through Argo CD too. So
the rules take `own`, and a guard beside them keeps the platform's own objects from the project
([Who may call a project](project-access.md#the-policies-of-a-projects-owners)). It is not in the quota, since a full one would
keep the platform's policies out.

## An example

```cue
_Resources: #Resources & (#CapabilityAdmission & {
	capability: "widgets"
	contact:    "the widgets team"
	resources: [{group: "example.com", resource: "widgets"}]
	rules: "widgets.example.com": {
		version: "v1"
		allowed: ["spec.color", "spec.parts[].name"]
		required: ["spec.color"]
		values: {
			"spec.public": [false]
			// What the definition fills in.
			"spec.logLevel": ["info"]
		}
		most: {"spec.size": "20Gi", "spec.replicas": 3}
		scale: "spec.replicas"
		annotations: "example.com": ["example.com/pause"]
		labels: "example.com": []
	}
}).out
```

A refusal names each field, its limit and whom to ask. All of the faults are in one
message:

```text
The project acme cannot use the capability widgets on the cluster marina in this way:
a project may not set spec.nodeName; spec.color is required; spec.size may be at most
20Gi. Ask the widgets team.
```

| Rule | What it says |
| --- | --- |
| `version` | The version of the kind that the paths are for. A write through another version is refused. |
| `allowed` | The only fields that a project may set, with those of `required`, `values`, `most`, `keys` and `scale`. |
| `refused` | Fields that a project may not set. Use it inside an allowed field, or without `allowed`. |
| `required` | Fields that have to be set, in each element of a list. |
| `values` | The values that a field may have, when it is set. |
| `most` | The most that a field may be, a number or a quantity, when it is set. |
| `keys` | The keys that a map may have, such as the parameters of a server. One that ends with a dot stands for each key that begins with it. |
| `scale` | The field that `kubectl scale` writes. Without it, a project cannot scale the object that way. |
| `annotations`, `labels` | Those that a project may set, for each domain. Other domains are free. |
| `checks` | What the rules above cannot say, in CEL, with a message. With `says`, CEL that gives a text, the refusal names what is wrong in the object, such as its host. |
| `exempt` | ServiceAccounts that the rules do not hold. |
| `platforms` | The domain of annotations that mark the platform's own objects of the kind, which the rules do not hold. Only where another policy keeps everyone else from writing them. |
| `own` | A condition in CEL that is true for a write of the platform's own, which the rules do not hold. It is for a kind that Argo CD writes for the platform and for projects. Read only what a project cannot write, such as the user and the tracking ID that Argo CD puts in. |

A path starts at the top of the object. `[]` after a list stands for each element.
`values` and `most` allow a field to be absent. Add it to `required` when its absence
is not safe, for example because upstream's own default is not.

## The list to follow for each kind

### 1. Read the kind for ways out of the project

Read upstream's API reference and the controller's code, and look for a field that:

- names a namespace, or an object that can be in another one, or selects across namespaces;
- takes a pod template, an image, a command, a volume or a ServiceAccount;
- picks a node, a tolerance, a priority, a storage class or a load balancer;
- gives an address that the controller itself calls, or follows a redirect to one;
- reads a file of the controller, or a Secret with the controller's own rights;
- gives a role with more rights, such as a database's superuser;
- turns off a protection, or asks for size, copies or time.

Look also at the annotations that the controller reads. No schema shows them. List the
ones to allow under upstream's domain, and leave the rest refused.

### 2. Write the rules

1. Use `allowed`. A field that a later release adds is then refused until someone reads
   it. Leave it out only when no other field of the kind can give access.
2. Name the smallest field that a project needs. An allowed field allows all that is in it.
3. Add each default of the definition to `values`, with the value that upstream puts
   there. The API server fills defaults in before it asks the rules, and the rules
   cannot tell a default from what a project wrote. Name each field of an object, and not the object.
   `TestKindRulesFields` lists the ones that you missed.
4. Do the same for what a mutating webhook of the controller fills in. Only a test on a
   cluster shows these.
5. Do the same for what the platform adds, such as a mutating policy that puts a
   backup plugin in each object. The rules see those fields too.
6. In `checks`, read the object as `dyn(object)`. Put `int()` around a number that comes
   from an optional before you do arithmetic with it.
7. Put a controller in `exempt` when it writes the platform's own objects of the kind in a
   project's namespace. KRO is one, for a `Cluster` behind a `Database`. Do not exempt Argo CD, or a
   controller that writes what a project tells it to.
8. Put such a controller in `makers` of `#CapabilityAdmission` too. A project that may use the platform's own kind,
   such as a `Database`, need not have the upstream capability, and the controller could not make the object there. It still needs the `Capability` object: while that is
   missing, every create of the kind is refused. So make the `Capability` before the rules, or together with them.

The kind's own controller needs no exemption to write the status, the metadata or a
finalizer. If it writes the spec, its writes have to obey the rules, or it has to be exempt.

A webhook keeps the value that an object has. So when a release changes a default, keep the old value in `values`
beside the new one, or the owner of an older object cannot change it.

A controller can also copy annotations of other domains to its pods, such as AppArmor's. Search its code for
them, and add their domain to `annotations`.

A new rule also holds for the objects that are there. The next change of the spec of one that breaks it is
refused, and nothing stops what already runs. List the objects before you make a rule stricter.

### 3. Limit how many

Admission cannot count objects. A `ResourceQuota` can, with `count/<resource>.<group>`.
The platform sets a project's quota in one place, `claimQuota`. It counts CloudNativePG's `Cluster`,
COSI's `BucketClaim`, `Workload`, kagent's `Agent`, Kubernetes' `CronJob` where the cluster offers it, and the Prometheus Operator's `ServiceMonitor`, `PodMonitor`,
`PrometheusRule` and, where the cluster has `prometheus-projects`, `AlertmanagerConfig`, Perses' `PersesDashboard` where the cluster has the dashboards, and all storage. To add a kind:

1. Add the figure to `#QuotaFigures` and `#Quota` in `holos/projects/projects.cue`.
2. Give it a default and a cap in `claimQuota` of `holos/clusters.cue`, for the garage and for tidepool. Start small.
   The default must not be below what a project on the cluster has now, or that project cannot
   make another one. Nothing that is there stops.
3. Add the figure to `holos/rendertest/quota_test.go` and `project_root_test.go`.

Set the number together with the sizes in `most`: the most that a project can take is
the one multiplied by the other. When you raise the size of a `Cluster` there, raise the room for a
restore, `claimQuota.restore`, to that size too.

### 4. Give the rights

`#CapabilityAdmission` makes two ClusterRoles for the kinds with rules,
`capability-<capability>-edit` and `capability-<capability>-view`. Kubernetes adds them
to its own `admin`, `edit` and `view`, which a project's owners, editors and viewers have. With `editors: false` only the
owners write the kinds. Declare them in `Contracts` too, or an editor of a project of the console who has a role of their own could write them.

- Look for upstream's own roles with a label `rbac.authorization.k8s.io/aggregate-to-*`.
  They can give projects other kinds of the same operator, which have no rules. Remove the label from those.
- Do not add a kind to a project role before its rules are on the cluster.

### 5. Let a project keep it in Git

There are two ways, and each has its own list:

- **The manifests of a claim**, in the platform's own repository, may hold the kinds of
  `#ProjectKinds` (`holos/manifests.cue`). Add the kind with its group and the reason. Give it
  an entry in `holos/resources.cue`, or the render does not take it. Name the `capability`
  whose rules hold the kind: on a cluster that does not offer it, Argo CD would write the kind
  with no rule, so there a project's `AppProject` leaves the kind out.
- **A project's own repository**, for both forms of project
  ([Keep a project's resources in git](project-git.md)), may hold the kinds of `GitKinds`
  (`holos/components/console-project-root.cue`). Those of `Contracts` that say `git: true` are
  in it. Declare the kind in the component that installs it, on the clusters that have it:

  ```cue
  Contracts: Widget: {
  	group:     "example.com"
  	resource:  "widgets"
  	adminRole: "capability-widgets-edit"
  	git:       true
  }
  ```

  A kind in `Contracts` is written from the console by a project's owners alone, so a form
  of the console for editors does not write it. For a kind that editors write, add an entry to
  `GitKinds` itself, with its `group`, `resource` and `kind`, and none to `Contracts`.

Argo CD writes with rights of its own. So `git: true` is safe only when the rules stop
everything that the project's owners may not do themselves. A refusal shows in the Application as a failed sync,
with the same message.

### 6. Tell people how to use it

The capability's `instructions` are what a person or an agent reads
(`GetCapability`). Put in them:

1. the fields that a project may set, each with its limit;
2. a whole example that the rules accept, which you ran as it stands;
3. how to see that it works, and how to connect to it;
4. what happens to the data when someone deletes it;
5. the quota that counts the objects, and what to do when it is full: `kubectl describe resourcequota
   -n my-project` shows what is used, and the project deletes something or asks for more;
6. whom to ask for more.

The refusals and the instructions name the same fields, so change them together.

### 7. Test it

| Test | What it finds | How |
| --- | --- | --- |
| `TestKindRulesFields` | A field in the rules that the definition does not have, and a default that the rules refuse | Reads the committed render of each cluster |
| `TestKindRules` | A rule that lets too much through, in a real API server | Add cases for the new kind, one for each way out of step 1 |
| On a cluster | What webhooks and controllers fill in | Apply the example of the instructions as an editor, with `kubectl` and from Git |

`TestKindRules` needs `KUBEBUILDER_ASSETS`; CI's Admission policies job runs it.
Run both tests again at each upgrade of the operator. A new default fails
`TestKindRulesFields`, and a new field is refused by `allowed`.

## Label what it provides

A label on an object says what it is for, in the platform's words and not the
product's. So a project, an agent or KRO finds a Postgres without knowing that
CloudNativePG runs it, and the product can change later. There is one label
for each thing, such as `provides.holos.run/postgres: "true"`, since one object can
provide several.

```bash
# The kinds that provide it. This needs the right to read definitions, which
# projects do not have.
kubectl get customresourcedefinitions -l provides.holos.run/postgres
# The project's objects of one of them.
kubectl get clusters.postgresql.cnpg.io -l provides.holos.run/postgres
```

Select on the label's key, as here. Find an object by its label, and connect to it by its
name, so that a second match never changes what an app uses. The label does not say that the
object is ready, and it grants nothing.

The cluster sets the labels. A project does not write them:

- One that is missing, wrong or not true is put right at each write, without a message.
- One on a kind that is not in the map is refused.
- Keep the labels out of manifests in Git. Argo CD would show one that the cluster takes away as a difference that
  never ends.
- Only what the project made is labelled. An object whose owner is a controller is not, and
  neither is one that KRO made, which has the label `kro.run/owned` and no owner.

### Add a kind to the map

1. Add the kind to `Provides.kinds` in `holos/components/provides.cue`:

   ```cue
   "widgets.example.com": {
   	component: "widgets"
   	version:   "v1"
   	labels: {
   		widget: {}
   		"widget-http": when: "object.?spec.?transport.orValue('') == 'http'"
   	}
   }
   ```

   `component` is the component that installs the kind. `when` is a condition in CEL on the
   object's own fields, for a label that is true of some objects alone. Read each field that can be absent as
   an optional, the `spec` too, with `?` and `orValue`. An object for which the condition fails gets no label.
2. Add `(#ProvidesPatches & {component: "widgets"}).out` to the patches of that component, which
   puts the labels on the kind's definition. `TestProvidesDefinitions` fails without it.
3. Add a case to `TestProvidesLabels` for each condition.
4. Name the label in the capability's `instructions`.

### Say how to connect to it

A label finds an object and does not say how to connect to it, and each kind keeps that in
another place. The entry of the map can say it in `connect`. The controller of the workloads
reads this as data, so a [`Workload`](project-capabilities.md#workloads-on-agent-substrate)
takes a connection from a new kind with no change of the controller:

```cue
"widgets.example.com": {
	component: "widgets"
	version:   "v1"
	labels: widget: {}
	connect: {
		kind:   "Widget"
		ready:  "object.status.conditions.exists(c, c.type == 'Ready' && c.status == 'True')"
		host:   "object.status.endpoint"
		suffix: ".widgets.example.com"
		port:   "object.status.port"
		tls:    "direct"
		secret: "object.spec.login.name"
		values: {
			username: expr: "object.spec.user"
			password: {key: "login", json: ["spec", "password"]}
			"ca.crt": {secret: "object.metadata.name + '-ca'", key: "ca.crt"}
		}
	}
}
```

| Field | What it says |
| --- | --- |
| `kind` | The kind, as a `Workload` names it in `source`. It has no group there, so no two entries may have the same one. |
| `ready` | Whether the object can be used, as its condition says it. |
| `host`, `port` | Where to connect. |
| `suffix` | What the host has to end with. Without it, the host has to be a Service of the object's own namespace. |
| `tls` | `direct` where the server takes TLS from the first byte. `none` for a server of the cluster that speaks HTTP or gRPC, leaves TLS to the mesh, and knows its caller by a token. `negotiated` is the rest, which a `Workload` cannot use. |
| `token` | With `none` alone: the audience of that token. The egress gateway puts the app's own token in `Authorization`, over what the app sends there. |
| `secret` | The name of the Secret with the login, in the project. |
| `values` | What an app takes beside the host and the port: `expr`, for what is no secret, or the `key` in the login's Secret or in the one that `secret` names. `json` is the way to the value in a JSON document. |

- `ready`, `host`, `port`, `secret`, `token` and `expr` are expressions in CEL. They read the object alone, and no Secret.
  **A host never comes from a Secret**, since an owner can write every Secret of the project, and could send
  an app to a host that nobody approved. Hold one that comes from a status with `suffix`.
- Use the names of `values` that the label's other kinds have, so that one provider can stand in for
  another. A Postgres has `database`, `username`, `password` and `ca.crt`.
- Name each key alone, and never a whole Secret. The Secret with a certificate can have its private key too.
- The controller gets the right to read the kind, one object at a time, from the same entry. A change of the map
  starts the controller again.
- `TestProvidesConnect` checks the expressions. Add the kind's own cases to it, one for each place that a
  value can be in.

### Label the objects that are there

The policies see a write. After the map changes, write each object of the kind once, with
a patch that changes nothing:

```bash
KIND=clusters.postgresql.cnpg.io
for ns in $(kubectl get namespaces -l holos.run/project -o name | cut -d/ -f2); do
  for o in $(kubectl -n "$ns" get "$KIND" -o name); do
    kubectl -n "$ns" patch "$o" --type=merge -p '{}'
  done
done
```

Argo CD shows no difference for a label that the cluster added. An object of Argo CD's with no labels at all can show
as out of sync once, and that sync writes the label.

When a kind leaves the map, its objects keep their labels, and stay free to change and to be deleted.
Take the labels off by hand.

## A kind of Kubernetes itself

A capability can name any namespaced kind of Kubernetes, such as the `Deployment`, the `StatefulSet` or the `CronJob`.
`#Capability` and `#CapabilityAdmission` take the kinds of `#OfferableKind` (`holos/clusters.cue`), as the definition of
the `Capability` does (holos-run/holos-api). Two are refused: the Secret, and every kind of
`rbac.authorization.k8s.io`. The core group is the empty string. Review a new one: the Holos API's connector
then reads and writes the kind as the person who asks.

- Other controllers write such a kind in a project's namespace too, and the admission rule holds for everyone. Name
  each of them in `exempt` or `makers`, or the rule refuses what it writes for a project that may not use the capability.
- The API server has no definition of the kind to read. So a test asks a real API server for the
  schema (`TestScheduledJobsRules`), and `TestKindRulesFields` leaves the kind out.
- The API server fills in more than a definition says, such as `dnsPolicy`. Write an object in that test and read it
  back to find each one.
- Its entry in `Provides.kinds` has `capability` in place of `component`, and only the objects have the label.
- Kubernetes' own roles `admin`, `edit` and `view` have the kind already. So a project can write it before the
  rules are there. List the objects that are there first.
- The platform broker does not count the objects of a kind whose group has no dot or ends in `.k8s.io`, since the right to
  list them would also read the platform's own. COSI's `BucketClaim` (`objectstorage.k8s.io`) is one of them.
