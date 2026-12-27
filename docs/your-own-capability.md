# Offer a capability of your own

This guide is for a platform engineer who built something for the projects on a
cluster and wants to offer it: people find it in the Holos Console, an owner
turns it on, and the cluster holds who may use it. It says how to install it,
try it, open it, limit it and take it away.

The guide uses one example, `maintenance-windows`. A project says when its app
may be interrupted, with a `MaintenanceWindow` in its namespace, and gets a
ConfigMap that says the same. Nothing acts on a window. It is there to show the
parts and not to be a service, so copy it and change it.

The kind here is your own. To let projects use a kind that somebody else wrote, such
as CloudNativePG's `Cluster`, read [Hand an upstream kind to
projects](upstream-kinds.md) too: such a kind also needs rules for its fields.

The words this guide uses:

| Word | Meaning |
|---|---|
| Capability | Something that your team offers to projects. |
| Kind | The custom resource that a project makes to use it, such as `MaintenanceWindow`. |
| Registration | The entry in Git that offers the capability on one cluster. It becomes a `Capability` object. |
| Available | The registration's `access` lets the project use it. |
| Enabled | It is on for the project: by default, by your list, or because an owner of the project turned it on. |
| Frozen | What a project made stays and runs, and cannot be changed. |

A project uses a capability when it is available to the project **and** enabled
for it.

## What the cluster needs

| Needs | Why |
|---|---|
| The Holos API, `holos-api` in the cluster's `components` | It holds the `Capability` object, says if it is ready, and gives Claude the instructions. |
| An enrolled platform broker, 0.27.0 or later ([install one](platform-broker.md)) | It reports the capability, its lists and its counts to the console. |
| `forms: true` in the cluster's `pins.holosAPI`, for a form | Without it the console can show objects and not make or change one. |
| `kro` in the cluster's `components`, for a kind made as the example's is | KRO makes the kind and what is behind it. With a controller of your own you do not need it. |

## The parts

| Part | In the example | Without it |
|---|---|---|
| 1. The kind, and what is behind it | the `ResourceGraphDefinition` in [`components/maintenance-windows`](../holos/components/maintenance-windows/maintenance-windows.cue) | The capability is not ready: `ResourceNotServed`. |
| 2. KRO's leave to make the kind | `KRO: teamCRDs` in [`components/maintenance-windows.cue`](../holos/components/maintenance-windows.cue) | `kro-crd-guard` refuses the kind's CRD, and the definition does not become `Active`. |
| | `KRO: teamChildren`, for a kind whose definition makes objects of an API group that KRO does not write yet | KRO is refused with `forbidden`, and the instance stays `IN_PROGRESS`. |
| 3. KRO's right to the kind | the ClusterRole `kro:maintenance-windows` | KRO sees no object, and nothing is made. |
| 4. The rights of a project's people | the ClusterRoles `maintenance-windows-edit` and `maintenance-windows-view` | Owners and editors are refused with `forbidden`, with `kubectl` and with a form. |
| 5. The admission rule | `#CapabilityAdmission` in the same component | **The limit holds nobody.** The console warns that the cluster does not enforce it, and `Enforced` is `False`. |
| 6. The registration, with a contact, a list and a form | [`maintenance-windows.cue`](../holos/maintenance-windows.cue), and the entry in [`clusters.cue`](../holos/clusters.cue) | Nobody can find it, and the rule refuses every create. |
| 7. The instructions | [`SKILL.md`](../holos/maintenance-windows/SKILL.md) | The capability is not ready: `NoInstructions`. |
| 8. The broker's right to count the kind, to read it for a list and to write it for a form | nothing to write: the render takes it from part 6 | The console shows `not counted`, an empty list, or a form that is refused. |

Parts 1 to 5 are one component, which installs the kind. Parts 6 and 7 offer it.
Keep them apart: when you stop to offer a capability, the admission rule must
stay.

Three things about these parts are easy to get wrong:

- **The roles are in Git and not made by KRO.** They carry the labels
  `rbac.authorization.k8s.io/aggregate-to-edit`, `-admin` and `-view`, which add
  the kind to what a project's editors, owners and viewers have. KRO may not
  write such a role.
- **Part 8 is only for a registration in `clusters.cue`.** If you bring the
  `Capability` object in another way, bring the ClusterRoles with the two labels
  that [the broker's guide](platform-broker.md#what-a-project-made) names. A form
  cannot write then, since only the render gives that right.
- **Your own controller in place of KRO** needs parts 1 and 4 to 7. If it writes
  the `spec` of the objects, name its ServiceAccount in `exempt` of the admission
  rule ([the rule's own section](../holos/README.md#the-admission-rule-of-your-own-capability)).

## Copy the example

1. Choose the ID, the API group and the kind. They are for good
   ([Names are for good](#names-are-for-good)). Use a domain that your
   organization owns for the group.
2. Copy `holos/components/maintenance-windows/`,
   `holos/components/maintenance-windows.cue`, `holos/maintenance-windows.cue` and
   `holos/maintenance-windows/SKILL.md`, and change the names in them.
3. Replace the ConfigMap in the definition with what your capability makes. KRO
   may write only some kinds, and only in the project's own namespace. The list
   is `KRO.children` in [`components/kro.cue`](../holos/components/kro.cue).
4. Add the component to `holos/registry.cue`, beside `maintenance-windows`, and to
   the `components` of the cluster in `holos/clusters.cue`.

You can also write part 6 in the console: **Capabilities**, then **Define a
capability**. The page checks each field, and builds the lists and forms with a
preview. It gives you a `Capability` object as YAML. Its `spec` has the same
fields as the entry in `clusters.cue`, and `cue import` turns YAML into CUE.

## Try it on your own project first

Claim a project in the console, so that you also test how people find the
capability. Then register it for that project alone:

```cue
clusters: <cluster>: providers: holosAPI: capabilities: "maintenance-windows": _MaintenanceWindows & {
	access: "Limited"
	projects: ["my-trial"]
	enabledByDefault: false
	contact:          "the platform team"
}
```

Render, commit and push, as for any other change.

- **Other projects see it too**, by its name and description, with the word that
  it is limited to other projects. They do not see which ones. So write the
  description for everyone from the start.
- **`contact` is what a refused person reads.** Write a team or a channel, not a
  person who can leave.
- **Leave out a list that is empty.** In a `Capability` that you write by hand,
  `enabledProjects: []` stays on the object after you turn the capability on by
  default, and the cluster refuses the change while Argo CD says `Synced`. The
  entry in `clusters.cue` drops an empty list for you.

## Check it

Do all five before you open it to anyone.

1. **It is ready and enforced.**

   ```bash
   kubectl -n holos-api get capabilities.api.holos.run maintenance-windows
   ```

   `READY` and `ENFORCED` are both `True`. If not, the reason is in the
   conditions:

   ```bash
   kubectl -n holos-api get capabilities.api.holos.run maintenance-windows -o jsonpath='{range .status.conditions[*]}{.type}{" "}{.status}{" "}{.reason}{" "}{.message}{"\n"}{end}'
   ```

   | Condition | When it is `False` |
   |---|---|
   | `ResourcesServed` | The cluster does not serve the kind. Look at the definition: `kubectl get resourcegraphdefinition maintenance-windows -o yaml`. |
   | `Enforced` | The admission rule is missing, or does not cover a create, a change and the scale of each kind. The Holos API reads the shape of the rule and not its expressions, so step 4 matters too. |
   | `ProjectsFound` | An ID in your lists is no project on the cluster, often a typing error. |

2. **The console has it.** On **Capabilities** it says Ready, on the right
   cluster, and the last report is of today. The broker sends a change within a
   minute, and everything once an hour.

3. **A project's owner can use it.** On the project's page in the console, press
   **Enable** and wait for the cluster's answer. Then make one with the form, and
   see it in the list with the state `ACTIVE`.

4. **Another project cannot.** Ask as an owner of a project that is not on the
   list. `--dry-run=server` makes nothing:

   ```bash
   kubectl create --dry-run=server --as oidc:jane@example.com --as-group oidc:/projects/other-project/roles/owner -f - <<'YAML'
   apiVersion: example.holos.run/v1alpha1
   kind: MaintenanceWindow
   metadata:
     name: my-app
     namespace: other-project
   spec:
     day: Sunday
     startHour: 2
   YAML
   ```

   The answer names the capability, the reason and your contact. An answer that
   only says `cannot create resource` comes from the roles and not from the rule:
   the project may not write the kind at all.

5. **It is counted.** After an hour, the capability's usage in the console shows
   your trial project. `not counted` means that the broker may not list the kind.

Last, ask Claude for it in a new session, in the words that a product engineer
would use. It should find the capability, ask the questions of your `SKILL.md`,
and make the object.

## Open it, limit it, and take it away

Each of these is a change of the registration in Git.

**Open it** to every project: `access: "Open"`, and take `projects` out.

**Limit it** again: `access: "Limited"` with `projects`. A project that is not on
the list and has made something is frozen, so look who uses it first:

```bash
kubectl get maintenancewindows.example.holos.run -A
```

**Take it away** in this order:

1. Set `access: "Withdrawn"`. Nobody can make a new one or change one. What
   exists keeps running, and can be read and deleted. The page of a project in the
   console lists what it has, with a delete for each one.
2. Tell the projects that the command above names. Wait until they have deleted
   what they have, or agree with them that you delete it. The console's usage
   shows who is left.
3. When nobody has one, take the entry out of `clusters.cue`.
4. Take the component out of the cluster's `components`, in a later change. KRO
   leaves the kind's CRD, so delete it last:

   ```bash
   kubectl delete crd maintenancewindows.example.holos.run
   ```

**Do not take the entry out first.** The admission rule reads the `Capability`
object. When the object is gone, the rule still refuses a new one, but it cannot
refuse a change: it must let the end of a delete pass, and without the object
it cannot tell one from the other. Do not remove the component while somebody
still has an object, since then nothing finishes its delete.

What a project may do in each state:

| A project may | Available and enabled | Limited to others, not enabled, or `Withdrawn` | Object deleted |
|---|---|---|---|
| make a new one | yes | no | no |
| change one | yes | no | yes |
| read and delete one | yes | yes | yes |

## On or off by default

With `enabledByDefault: true`, each project that the capability is available to has
it at once. With `false`, an owner of the project enables it in the console, or you
list the project in `enabledProjects`. Choose `false` when the capability costs
money, or when a team should decide to depend on it.

**Before you turn it off by default**, look who relies on the default. Each project
that has an object, and that nobody enabled by name, is frozen when the default
goes. So put those projects in `enabledProjects` in the same change:

```cue
enabledByDefault: false
enabledProjects: ["my-trial", "payments"]
```

**Before you turn it on by default**, take `enabledProjects` out in the same
change. It is read only while the default is off, and the cluster refuses the two
together. After that change, compare the object on the cluster with Git, and do not
trust `Synced` alone.

An owner can turn off only what an owner turned on, and not the default or your
list.

## What a freeze does not cover

A project is frozen when the capability is limited to others, turned off or
withdrawn. The rule then refuses a new object, and a change or a scale of one that
is there, so autoscaling stops too. These go on:

- **What is there keeps running**, and costs what it costs. A freeze is no stop.
- **What is behind the object can still be changed** by somebody with a right to
  it. A project's editor may write the ConfigMap of a window, for example, and KRO
  writes it back.
- **Labels, annotations, finalizers and the status** of the object can change, so
  that controllers go on and a delete can end.
- **A new version of your definition** changes what is behind every object,
  frozen or not. That is yours to do.

**An object that a project holds in Git** shows nothing while its manifest stays
the same. When somebody changes the manifest, Argo CD's sync fails, and the message
of the sync is the refusal, with the reason and your contact. The object stays as
it was. To end it, take the change back in Git or make the capability available
again.

A project claimed in Git may hold only the kinds of `#ProjectKinds`
([`manifests.cue`](../holos/manifests.cue)) in its own manifests. Add your kind
there to allow it.

## Names are for good

- **The ID of the capability** is in the choices that owners made, in the counts,
  and in what people and Claude know. A rename is a new capability, and the
  withdrawal of the old one. The display name can change at any time.
- **The group and the kind** cannot be changed while objects exist. Add a version
  of the kind for a new shape. Give each served version the same defaults: a
  version with one more default changes the object with every write, and the rule
  refuses that write while the project is frozen.
- **The ID of a project** on one of your lists belongs to whoever claims that ID
  next. When a project is released, take it out of your lists.

## Write the list and the form

`lists` and `forms` say how the console shows and makes what a project has. A path
names one field, such as `spec.day`.

- **What you name leaves the cluster.** The value of each field in a list or a form
  goes to the Holos Console, for the members of the project alone. Name settings
  and states, such as a size or an address. Never name a field with a secret or
  with what a project's customers wrote.
- **A wrong path shows nothing**, and no check on the cluster finds it. The example
  has a test for its own paths, `TestMaintenanceWindows` in `holos/rendertest`. The
  console's page finds one when you paste the kind's CRD into it.
- **A form has no rules of its own.** The kind's schema decides if a value is right,
  so put the limits in the schema. The person reads only that the cluster does not
  accept one of the values, and not which one, because the words of a refusal do not
  leave the cluster. So say the limits in the `help` of each field too.

## Write the `SKILL.md`

Claude reads the instructions through the cluster's connector when a person asks
for the capability. They stay on the cluster. They are one Markdown document of
at most 8 KiB, with a `name` and a `description` in the header. Write four parts:

1. **What to ask the person** before anything is made: what only they know, such as
   a time zone, a size or a name. Say the limits, so that Claude does not have to
   try them.
2. **The manifest**, complete, with values that work. The same object goes to
   `kubectl apply` and to the connector's `CreateCapabilityObject`, for a person
   whose Claude has no shell.
3. **How to see that it worked**: the command, the state that means ready, how long
   it takes, and where the result is. Also say what to do when the API server
   refuses.
4. **How to delete it**, what goes with it, and that Claude asks first.

Leave out who may use it: the cluster answers that for each project. Leave out
secrets, and host names that only some people may know, since every member of a
project that asks can read the instructions.
