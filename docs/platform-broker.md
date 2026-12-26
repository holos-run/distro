# The platform broker: install, operate and uninstall

This guide is for a platform engineer who installs the platform broker on a
cluster and did not build it. The broker connects one cluster to the Holos
Console. When a person claims a project in the console, the broker makes the
project's namespace on the cluster. When a person releases a project, the
broker cuts access, and deletes the namespace after a hold.

You need a kubeconfig that is a cluster admin of the cluster, a checkout of
the repository that Argo CD syncs, and the Cluster Admin role in your
console organization. An owner of the organization can do the same.

The words this guide uses:

| Word | Meaning |
|---|---|
| Root | The cluster-scoped `ProjectRoot` of one project. KRO makes the project's namespace, and what is in it, from the root. |
| Claim | A person puts a project on a cluster in the console. |
| Release | A person takes a project off a cluster in the console. |
| Hold | The time between a release and the delete of the namespace. |
| Managed | The state of a cluster in the console once its broker enrolled. |

## Install

### 1. Check what the cluster needs

The render refuses a cluster that names `holos-broker` without these. The
error names what is missing.

| Needs | Where you set it |
|---|---|
| The components `kro` and `console-project-root` | the cluster's `components` in `holos/clusters.cue` |
| holos-controller 0.28.0 or later | `pins.holosController` in `holos/pins/<cluster>.cue` |
| holos-authenticator 0.26.0 or later | `pins.holosAuthenticator` |
| `delegatedWrites.enabled: true`, with the audience of your cluster | `holos/clusters.cue` |
| The broker's version and digest | `pins.holosBroker` |

Three more things the render does not check:

- **The project agent.** From 0.19.0 the broker puts no agent in a project it
  makes. Name `holos-agent` and set `pins.holosAgent` all the same: the render
  needs it on a cluster that names `kro`, and a release removes the agent an
  older broker made.
- **Constrained impersonation.** It needs Kubernetes 1.36 or later. On an
  older cluster set `constrainedImpersonation: false`. The broker then makes
  each root as itself, and the audit log names the broker and not the person.
- **The network.** The broker opens TCP 443 to the console, to
  `enroll.holos.build` and to `uplink.holos.build`. It takes no connection in.
  Inside the cluster it also reaches the authenticator, and the Holos API where
  the cluster takes changes from the console's forms.

### 2. Register the cluster in the console

Open **Clusters** in the console and choose **Register a cluster**. The new
cluster is unmanaged: a name, and nothing more. Its page shows two values you
need next:

- **Delegated writes: issuer**
- **Delegated writes: client ID**, such as
  `organizations/example-bank/clusters/prod-1`

### 3. Set the site's values

In the cluster's entry in `holos/clusters.cue`, or in your site directory
([A site of your own](sites.md)), add `holos-broker` to `components` and set
these. Use your own values for the audience and the policy:

```cue
delegatedWrites: {
	enabled:  true
	issuer:   "https://console.holos.build"
	audience: "organizations/example-bank/clusters/prod-1"
}
broker: claimPolicy: {
	allowedDomains: ["example.com"]
	allowedEmails: ["contractor@example.net"]
	maxProjectsPerPerson: 3
	maxProjects:          50
	hold:                 "720h"
}
```

`issuer` is the console page's issuer, and `audience` is its client ID.
`broker.claimPolicy` becomes the `ClaimPolicy` named `default`:

| Field | Meaning | Default |
|---|---|---|
| `allowedDomains` | Anyone with an email address at one of these domains may claim | none |
| `allowedEmails` | These addresses may claim too | none |
| `maxProjectsPerPerson` | How many projects one person may hold on the cluster; 0 is no cap | 0 |
| `maxProjects` | How many projects the cluster may hold; 0 is no cap | 0 |
| `hold` | How long a released project is kept; at least `1h` | `720h`, 30 days |

With no domain and no address, nobody may claim. Always change the policy in
git: Argo CD puts back a change made with kubectl.

Where the cluster runs the Holos API, the broker also tells the console [what
the cluster offers its projects](#what-the-cluster-offers), and where the
cluster's connector is. The address is the Holos API's own unless you set
another. Say whether Claude's cloud can reach it. It cannot reach a name that
only your network resolves, and the console then sends people to Claude Code:

```cue
broker: connector: {
	url:            "https://holos-api.dev-east.example.com/mcp"
	cloudReachable: true
}
```

In `holos/pins/<cluster>.cue`, set the version and the digest of the broker's
image. Each [release of holos-run/agent](https://github.com/holos-run/agent/releases)
names the digest in its notes:

```cue
holosAgent: version: "0.18.0"
holosBroker: {
	version: "0.20.0"
	digest:  "sha256:7e182f217333689b2bd331a37388a94ca53dee12d17c3f469a9b4a73a6d4ab94"
}
```

### 4. Render, commit and sync

```bash
holos/render.sh
```

Commit your change together with `holos/deploy/`, and merge it to the branch
Argo CD syncs. Then wait for the Application:

```bash
kubectl -n argocd get applications.argoproj.io holos-broker
```

The broker now runs and waits, without limit, for its enrollment token. Its
condition `Enrolled` says `ProvisioningTokenInvalid`, that the Secret
`holos-broker-provisioning` has no token. That is correct here: git holds the
Secret empty.

### 5. Enroll the broker

1. Open the cluster's page in the console. Under **Enroll a broker**, choose
   **Issue token**.
2. The console shows three kubectl commands. The last one holds a one-time
   URL. The URL works once, so do not open it in a browser. The token in it
   lasts 7 days.
3. Make sure that kubectl points at the cluster you enroll. The first broker
   to enroll fixes which cluster this is, by the UID of `kube-system`.
4. Copy the commands from the console and run them in order, as they are.
   The namespace is always `holos-broker`:

   ```
   kubectl create namespace holos-broker --dry-run=client -o yaml | kubectl apply --server-side=true -f -
   kubectl wait --for=jsonpath='{.status.phase}'=Active namespace/holos-broker --timeout=60s
   kubectl apply -n holos-broker --server-side=true -f <the one-time URL>
   ```

   The first two change nothing here, since the package made the namespace.

The URL's Secret is `holos-broker-provisioning`. Git holds it empty, and Argo
CD ignores its data, so the token never enters git. The broker sees the token
within seconds, enrolls and deletes it.

If you applied the token on the wrong cluster, cancel it on the page before
that broker connects. The cluster is then unmanaged again.

## The signal that it works

Check these three, in this order.

**1. The broker's conditions.** Each must be `True`:

```bash
kubectl -n holos-broker get configmap holos-broker-status -o jsonpath='{.data.status\.json}' | jq -r '.conditions[] | [.type, .status, .reason, .message] | @tsv'
```

| Condition | Healthy reason | It says |
|---|---|---|
| `Enrolled` | `Provisioned` | The console gave the broker its identity. |
| `UplinkConnected` | `Connected` | The broker reaches Holos. |
| `IdentityValid` | `Valid` | The identity has not expired. It lasts 90 days, and the console renews it from 30 days before its end. |
| `Records` | `Handled` | The broker acted on every record the console sent. |
| `ImagePinned` | `Pinned` | The broker runs the image git pins. `EmergencyUpdateOff` is healthy too, where you opted out. |
| `Publishing` | `Allowed` | The allowlist denied no message since the broker started. |
| `CapabilitiesReported` | `Reported` | The console has what the cluster offers its projects. `NoHolosAPI` is healthy too: the cluster runs no Holos API, and the console knows. |
| `ProjectObjectsReported` | `Reported` | The console has what the projects made with the capabilities. `ObjectsUnreadable` names a kind that the broker has no right to read, or that the cluster does not serve. |
| `UsageReported` | `Reported` | The console has the counts of what the projects made. `KindsNotCounted` names a kind that the broker has no right to list, or that the cluster does not serve. |

**2. The cluster's page in the console.** Under **Broker**, the state is
**Managed**, the badge says **Connected**, and **Broker version** is the
version you pinned. Under **Claim policy** you see your policy.

**3. A test claim.** Claim a project on the cluster in the console, as a
person the policy allows. Its state on the project's page reaches **Ready**.
On the cluster, its root is `ACTIVE`:

```bash
kubectl get projectroots
```

Release the test project when you are done. Its namespace stays until the
hold ends.

## What the broker may do

This is every right the broker's account has, one line for each rule: where,
the resource, the names it is held to, and the verbs. The list is the one the
package's test holds the render to.

```
<each root's namespace>: configmaps [holos-agent-status] get
<each root's namespace>: console.holos.run/holosagents [holos-agent] delete
<each root's namespace>: rbac.authorization.k8s.io/rolebindings delete,list
<each root's namespace>: secrets [holos-agent-provisioning] create,patch
cluster: api.holos.run/staticsites get,list,watch
cluster: api.holos.run/staticsites list
cluster: api.kagent.dev/agents get,list,watch
cluster: api.kagent.dev/agents list
cluster: api.kagent.dev/agenttemplates list
cluster: api.kagent.dev/harnesses list
cluster: api.kagent.dev/remotemcpservers list
cluster: argoproj.io/applications get
cluster: configmaps [holos-project-adoption] get
cluster: console.holos.run/projectroots delete,get,list,patch,watch
cluster: example.holos.run/maintenancewindows get,list,watch
cluster: example.holos.run/maintenancewindows list
cluster: monitoring.coreos.com/alertmanagerconfigs list
cluster: monitoring.coreos.com/podmonitors list
cluster: monitoring.coreos.com/prometheusrules list
cluster: monitoring.coreos.com/servicemonitors list
cluster: namespaces get,patch
cluster: perses.dev/persesdashboards list
cluster: policy.cert-manager.io/certificaterequestpolicies [deny-all] use
cluster: postgresql.cnpg.io/clusters get,list,watch
cluster: postgresql.cnpg.io/clusters list
cluster: postgresql.cnpg.io/databaseroles get,list,watch
cluster: postgresql.cnpg.io/databaseroles list
cluster: rbac.authorization.k8s.io/clusterroles delete
cluster: resourcequotas [platform-quota-ask-site-owners] get,list,watch
cluster: security.istio.io/authorizationpolicies list
cluster: toolhive.stacklok.dev/mcpauthzconfigs list
cluster: toolhive.stacklok.dev/mcpservers get,list,watch
cluster: toolhive.stacklok.dev/mcpservers list
holos-api: api.holos.run/capabilities get,list,watch
holos-broker: apps/statefulsets [holos-broker] get,patch
holos-broker: configmaps [holos-broker-status,holos-broker-placements] get,patch
holos-broker: console.holos.run/claimpolicies get,list,watch
holos-broker: events create
holos-broker: secrets [holos-broker-provisioning] delete,get
istio-ingress: secrets delete
```

Admission policies hold five of these to less than RBAC can say:

| Right | Held to |
|---|---|
| Delete RoleBindings | `<project>-owners`, `<project>-editors`, `<project>-viewers` on a cluster that pins `holosAuthenticator.viewers`, `<project>-owners-holos-api`, `<project>-editors-holos-api` and `<project>-viewers-holos-api` in the project's namespace; and, once that namespace is labelled as released, each one there with a subject that is not a ServiceAccount of the namespace itself |
| Delete ClusterRoles | `project-root-<project>-writes-identity` |
| Delete Secrets in `istio-ingress` | `sites-project-<project>-tls`, the certificate of the static sites of a project claimed through the console. Not one of a project claimed in git, and not the platform's own |
| Patch Namespaces | the label `console.holos.run/adopt`; and, on the namespace of a project claimed in Git, the annotations `holos.run/enabled-capabilities`, `holos.run/approved-hosts`, `holos.run/approved-paths`, `holos.run/approved-access`, `holos.run/stops`, `holos.run/model-shares`, `console.holos.run/enabled-capabilities-revision` and `console.holos.run/stops-revision` |
| Patch the StatefulSet | the image of its own container, by digest |

The `deny-all` line is a right of every account on the cluster, and approves
nothing. The two `staticsites` lines come from the capability `static-sites`, the
four of `postgresql.cnpg.io` from `postgres`, the three of
`monitoring.coreos.com` and the one of `perses.dev` from `telemetry`, and the two
`maintenancewindows` lines from the [example](your-own-capability.md) of a capability of your own. A line
with `list` alone is there for each kind that a capability offers, so that the
broker can [count its objects](#how-many-objects-each-project-made). The other
is there for each kind that a capability [lists in the console](#what-a-project-made). The `holos-api`
line is there only where the cluster runs the Holos API, and the `istio-ingress`
line only where it has [static sites](static-sites.md). Where
`constrainedImpersonation` is `false`, the broker may also create roots.

The broker makes a root as the person who claimed, through the
authenticator, and not as itself. [Delegated writes](delegated-writes.md)
says how. The same holds for a change that a person makes with a form in the
console, such as sharing a static site (holos-broker 0.26.0 or later): the
broker has no right of its own to make it, so no line above names one. The same
holds for the delete of an object in the console (0.31.0 or later). The
`applications` line is there for it: the broker reads which Git repository holds an
object, since Argo CD makes such an object again.

## What the broker sends to the console

The broker sends seven messages: the state of each project on the cluster, its
answer to each request, your claim policy, each capability the cluster
offers, the projects claimed in Git, what each project made with a
capability, and how many objects each project made. Each passes an allowlist
that denies by default. The rules name each field, so a field they do not name
does not leave the cluster. The text of a message is always one sentence of a fixed list, but for the words you wrote to
describe a capability or a project claimed in Git, and the values of
[what a project made](#what-a-project-made). An error of the Kubernetes API or of KRO stays in the broker's
log on the cluster. [The broker's
document](https://github.com/holos-run/agent/blob/main/docs/broker.md#what-the-broker-sends)
quotes the rules and the list, and says what the allowlist does not cover.

The state of a project names, by email address, each person on the project
who has no account on the cluster yet. Your claim policy includes
`allowedDomains` and `allowedEmails`, which the console shows.

### What the cluster offers

Where the cluster runs the Holos API, the broker reads the `Capability`
objects in the namespace `holos-api` and reports all of them, 200 at most, when
one changes and once an hour. People and their Claude then find them in the
console. This needs holos-broker 0.20.0 or later.

| Leaves the cluster | Stays on the cluster |
|---|---|
| The ID, the display name, the description, the category and the contact | The instructions |
| The access, and whether it is on by default | |
| Whether it has instructions, so whether people use it with `kubectl` | |
| Its lists and forms, which say how the console shows and changes what a project made: labels, help texts, and the names of kinds and fields (holos-broker 0.24.0 or later) | The values of every field that they do not name. The next section has the ones they name. |
| Whether it is ready and enforced, with a reason of one word | The message of each condition, which can name hosts and projects |
| For a limited one, or one that is off by default, the console's projects on this cluster that your lists name | The other names in your lists, such as a project claimed in Git. The console gets their number. |
| The address of the cluster's connector, and whether Claude's cloud can reach it | |

The console stops to say what the cluster offers when it has heard nothing for
two hours.

### What a project made

A capability can have a list of a kind (`lists`), such as the static sites of a
project. The broker then reports the objects of that kind in the namespace of
each project, so that the project's page in the console can show them. This
needs holos-broker 0.25.0 or later.

| Leaves the cluster | Stays on the cluster |
|---|---|
| The name of each object | Every other field of the object, also its labels and its annotations |
| The value of each field that a column of the list, its link, or a field of a form names. For a column of the format `Count`, the number of entries alone. | The objects in a namespace that is not a project's |
| How many objects there are | The objects of a project that a person released |
| The UID of each object, and whether it is being deleted | |
| What makes an object again: the Argo CD Application with the address of its Git repository, or the kind and the name of the object that owns it | Every other field of the Application or the owner |

For the static sites these are the name, the address, the state, who published
it and when, the email addresses of the people it is shared with, and the number
of people it is shared with for a time. No page or file of a site leaves the
cluster.

- **Who sees it.** The members of the project alone: its owners, editors and
  viewers. The owners of the organization and the staff of Holos do not, unless
  they are members of the project.
- **When it sends.** Within seconds of a change, and once an hour. A project
  that changes all the time is sent once each 30 seconds.
- **The limits.** One list has at most 500 objects, and the report of a
  project at most 256 KiB. The oldest objects are left out, and the console
  says that the list is cut.
- **Projects claimed in Git** are reported too, unless you
  [withhold them](#the-projects-claimed-in-git).
- **To report nothing of a capability**, take its list and its forms away. For
  the static sites, set `lists: []` and `forms: []` in
  `providers.holosAPI.capabilities`.

The broker reads the kinds through the ClusterRole
`holos-broker-project-objects`, which aggregates each ClusterRole with the
label `console.holos.run/aggregate-to-holos-broker-project-objects: "true"`. The
package has one for the kinds that `providers.holosAPI.capabilities` lists. If
you bring a `Capability` with a list in another way, bring such a role with it,
with `get`, `list` and `watch` on the kind and nothing else.

### How many objects each project made

The broker counts the objects of each kind that a capability offers
(`resources`) in the namespace of each project, and reports the numbers by day.
So your team and a product team can see the same numbers when they talk about
who relies on what. Holos has no prices and prescribes no chargeback. This needs
holos-broker 0.27.0 or later.

| Leaves the cluster | Stays on the cluster |
|---|---|
| The ID of the project, the capability, the kind, and the highest number of objects that the broker saw on the day | The name and every field of the objects |
| Which kinds the broker could not count | The objects in a namespace that is not a project's |

- **A day** is a day in UTC, by the broker's clock. The broker counts each
  minute, and sends the last seven days once an hour. So the console loses no day
  when the broker has no connection for less than a week.
- **A released project** is counted until its namespace is deleted.
- **Projects claimed in Git** are counted and named too, unless you
  [withhold them](#the-projects-claimed-in-git). One setting is for both.
- **Not counted is not zero.** A kind that the broker may not list is reported as
  not counted.

**The right to list is more than the broker uses.** The broker asks for the
metadata of the objects alone, and keeps only their number. Kubernetes has no
right for the metadata alone, so the right to list a kind reaches whole objects,
such as the email addresses that a static site is shared with. The broker's rules
let no such field leave the cluster in a count.

The broker lists the kinds through the ClusterRole `holos-broker-usage`, which
aggregates each ClusterRole with the label
`console.holos.run/aggregate-to-holos-broker-usage: "true"`. The package has one
for the kinds that `providers.holosAPI.capabilities` offers. If you bring a
`Capability` in another way, bring such a role with it, with `list` on the kind
and nothing else. To count nothing of a kind, give the broker no such role.

### The projects claimed in Git

The projects your team claims in Git (`holos/projects/`) are not claimed
through the console. The broker reports the ones of its cluster, so that the
console shows them too, marked **From Git**. This needs holos-broker 0.22.0 or
later.

- **What it sends.** The project's ID, its `displayName` and `description`, and
  the email addresses of its owners, editors and viewers. It sends all of them
  within about two minutes of a sync that changes one, and once an hour.
- **Who sees it.** Each member of the console's organization sees the project
  and its owners. Only the project's owners, the organization's owners and the
  staff of Holos see the editors and viewers.
- **Who is an owner.** The console knows an owner by the email address of their
  account, once it is verified. An owner with no account is shown, and can do
  nothing in the console.
- **Where it changes.** In Git alone. The console shows the project and its
  members and cannot change them.
- **A project with the same ID in the console** is another project. The console
  shows both and does not join them.

The broker reads the projects from the ConfigMap `holos-broker-git-projects`,
which the package renders from the claims, and needs no right for it. A project
claimed with an `App` object is not a claim in Git, so it is not reported.

To keep the projects claimed in Git from the console, set this. The broker then
reports that you withhold them, and the console drops the ones it had. The broker
then sends [no count](#how-many-objects-each-project-made) of them either:

```cue
broker: reportGitProjects: false
```

To say what a project is for, set both fields in its claim. They also go on its
namespace, as [the annotations of a project claimed in the
console](#the-projects-name-and-description) do:

```cue
projects: "tax-assistant": {
	displayName: "Tax assistant"
	description: "Answers questions about taxes."
	owners: "dana@example.com": _
}
```

### A rule of your own

**Add a rule of your own** with this site value, a CEL expression over
`subject`, `message` and `fields`. A message leaves only when the broker's
rules and yours both allow it, so yours can narrow and never widen. This one
keeps the addresses of people who have no account yet on the cluster. The
console then does not see a project as **Ready** while someone waits:

```cue
broker: publishRule: #"!("pending_members" in fields)"#
```

**Try the rule before you commit it.** The command tries it on a sample of
each message and connects to nothing:

```bash
kubectl -n holos-broker exec statefulset/holos-broker -- /holos-broker check-rule '!("pending_members" in fields)'
```

A rule denies a whole message and not one field of it, and the broker does
not send a denied message again. If it denies one capability, the broker sends
none of them, since the console takes them only as a whole. The broker still does its work on the
cluster, and the console does not learn of it. The broker logs each message
that it sends or denies, and `deniedMessages` in its status counts the denied
ones. A rule that does not compile denies every message.

## What is not defended

Know these limits before you install:

- **A stolen broker key.** The console still gives a broker the enrollment of
  a project agent on its cluster, although a broker from 0.19.0 never asks for
  one. Whoever holds the broker's key can get it.
- **A compromised console.** It can claim projects for people your policy
  allows, and it can sign owner changes. It cannot run code on the broker.
- **The offline Holos release key.** Whoever holds it can run an image as the
  broker on every cluster that has not opted out of the emergency update.
- **The audit log.** It names the broker, and not the person, for each
  release and each delete, and for a claim where the cluster has no
  constrained impersonation. The console records who asked.

## The emergency update

Holos can move brokers to a fixed image when a serious flaw is found in the
broker. Holos uses this path for that one case and never to ship a release.
The update names one image by digest and the versions it replaces. An offline
Holos key signs it, and the broker verifies the signature itself.

The broker then sets the image of its own StatefulSet. It returns to git's
pin once git pins a version that the update does not replace. So after an
emergency update, pin the fixed release in git.

**Opt out** with this site value. The render then leaves out the broker's
right on its StatefulSet, and the broker declines each update:

```cue
broker: emergencyUpdate: false
```

**See whether one was applied** in any of these places:

- The cluster's page in the console, which names the update, its version and
  its reason. The page can be up to 15 minutes behind the cluster.
- The condition `ImagePinned`, which is `False` with the reason
  `EmergencyUpdateInEffect`.
- An event on the StatefulSet, which Kubernetes keeps for a short time:

  ```bash
  kubectl -n holos-broker get events --field-selector involvedObject.name=holos-broker
  ```

**If the emergency image does not start**, the broker cannot move itself
back. Set the image to git's pin:

```bash
kubectl -n holos-broker set image statefulset/holos-broker "broker=$(kubectl -n holos-broker get statefulset holos-broker -o jsonpath='{.metadata.annotations.console\.holos\.run/broker-image}')"
```

## Owners, editors and viewers

An owner of a project adds people on the project's page in the console. The
console signs the full lists, and the broker writes them to the root. KRO
then makes a Keycloak group for each role and puts each person in one, by
email.

| Role | On the cluster |
|---|---|
| Owner | `admin` in the project's namespace with `kubectl`, and the writes the console makes for them |
| Editor | `edit` in the project's namespace with `kubectl` |
| Viewer | Opens the project's sites. `view` in the project's namespace with `kubectl`, on a cluster that pins `holosAuthenticator.viewers`: it reads the logs too, and no Secret. No access with `kubectl` on any other cluster. |

On a cluster that runs the Holos API, each role also has its rank in the API:
admin, editor or viewer of the project's objects.

A person with no account in the platform's Keycloak holds nothing back. They
join their group once they have one. Until then the project's page says who
waits. To see it on the cluster, for a project named `demo`:

```bash
kubectl get projectroot demo -o jsonpath='{.status.pendingMembers}'
```

A person who loses a role leaves its group. A token they already have names
the group until it expires.

An owner can also keep the project's resources in a git repository, where the
platform allows it: [Keep a project's resources in git](project-git.md).

## The project's name and description

An owner names and describes the project on its page in the console. The
broker writes both to the root, and KRO writes them to the project's namespace
as the annotations `holos.run/display-name` and `holos.run/description`, so
people and agents on the cluster can see what the project is for. To read the
description of a project named `demo`:

```bash
kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/description}'
```

On a cluster that runs the Holos API, its projects and their MCP tools carry
both too. Change them in the console: KRO puts back a change made on the
namespace. They need holos-agent and holos-broker 0.17.0 or later. The
broker's messages to the console never hold either.

## What the project's owners enabled

A capability that you offer with `enabledByDefault: false` is off for a project
until you list the project in `enabledProjects`, or an owner of the project
enables it. The owner does that in the console, for each cluster of the project,
and can turn it off again. An owner cannot enable a capability that `access`
leaves the project out of, nor turn off one that is on by default or that you
enabled.

The broker writes the choice to the root as `spec.enabledCapabilities`, and KRO
writes it to the project's namespace as the annotation
`holos.run/enabled-capabilities`, with a comma between two. A project claimed in
Git has no root, so the broker writes the annotation itself, and only for a
person whom the claim names as an owner. The Holos API and the admission rule of
the capability read the annotation. To see what the owners of a project named
`demo` enabled:

```bash
kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/enabled-capabilities}'
```

An admission policy, `holos-broker-enabled-capabilities`, refuses a change of the
annotation by anyone else, also by you: enable a capability for a project in the
capability's `enabledProjects`, in Git. When an owner turns a capability off,
what the project made with it keeps running, and nobody makes or changes one. The
console lists what still runs, and offers to delete it as the owner
([Objects that people delete in the console](delegated-writes.md#objects-that-people-delete-in-the-console)).
This needs holos-broker 0.23.0 or later.

## The hosts that the project's owners approved

An owner of a project can approve a host outside the cluster for one app or
agent, and take the approval back. The cluster holds the approvals, so its rules
hold when the console cannot be reached. **Your lists always win**: the broker
refuses an approval of a host that you deny, of a host of a model provider and of
a name in the cluster, and gives the reason to the console
([Hosts outside the cluster](outside-hosts.md#what-an-owner-can-approve)).

The broker writes the approvals to the root as `spec.approvedHosts`, and KRO
writes them to the project's namespace as the annotation
`holos.run/approved-hosts`. For a project claimed in Git the broker writes the
annotation itself. The policy `holos-broker-enabled-capabilities` lets nobody
else change it. A project has at most 100. To see the ones of a project named
`demo`:

```bash
kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/approved-hosts}'
```

The broker reads what you deny from the ConfigMap `holos-broker-host-lists`, which
the render makes from `outsideHosts`. When you deny a host that an owner approved,
the broker takes the approval away within minutes.

The broker's log has a line for each approval that is applied, refused or taken
back:

```bash
kubectl -n holos-broker logs statefulset/holos-broker | grep host_approval
```

**The paths that the owners opened to programs** go the same way, from
holos-broker 0.34.0 and on a cluster that runs the capabilities
([Programs](project-capabilities.md)). The field of the root is
`spec.approvedPaths`, the annotation `holos.run/approved-paths`, the ConfigMap
`holos-broker-path-lists`, made from `capabilities.programPaths`, and the lines
of the log have `path_approval`.

**Who the owners let in**, an app of another project or a block of addresses, goes the same way too, from holos-broker
0.35.0 and on a cluster that runs `capabilities-access`
([What an owner approves in the console](project-access.md#what-an-owner-approves-in-the-console)). The field of the root is
`spec.approvedAccess`, the annotation `holos.run/approved-access`, and the lines of the log have `access_approval`. The broker
judges none of them: `capabilities-access` does, and says so in the annotation `holos.run/access-state`, which the
broker sends to the console.

| Field | What it has |
|---|---|
| `event.name` | `host_approval.applied`, `host_approval.refused` or `host_approval.removed` |
| `holos.project` | the project |
| `client.service.kind`, `client.service.name` | the app or agent |
| `server.address` | the host |
| `holos.approver` | the ID in the console of the owner who approved it, never their email. A removed one has none |
| `reason` | why a refused one is refused |

This needs holos-broker 0.29.0 or later, and a console that sends approvals.

## The limits that the project's owners raised

An owner of a project claimed in the console raises a limit of the project, such as
its memory or how many databases it may have, with no pull request to you. **Your
maximum always wins.** You set the default and the maximum of each limit in
`claimQuota` of the cluster, in `holos/clusters.cue`
([A claim's quota](../holos/README.md#a-claims-quota)):

- The broker refuses a raise above the maximum, and the console tells the owner what
  is used, the limit and the maximum.
- KRO holds each figure to the default and the maximum again when it writes the
  `ResourceQuota`, and adds the room for a restore on top. So a root that somebody
  changed by hand never gives a project more.
- When you lower a maximum, a project whose owner raised the limit above it goes down
  to it, within minutes of the sync. What runs keeps running.
- When you raise a maximum, the owners can use the new room at once.

The broker writes the raises to the root as `spec.limits`, in millicores for CPU, MiB
for memory and storage, and a number for a count. To see what the owners of a project
named `demo` raised, and its quota:

```bash
kubectl get projectroots.console.holos.run demo -o jsonpath='{.spec.limits}'
```

```bash
kubectl -n demo describe resourcequota platform-quota-ask-site-owners
```

The broker reads the figures from the ConfigMap `holos-broker-limits`, which the
render makes from `claimQuota`. A project claimed in Git takes no raise from the
console: its limits are the `quota` of its claim, and a pull request changes them.

The broker's log has a line for each limit that is raised, lowered or refused:

```bash
kubectl -n holos-broker logs statefulset/holos-broker | grep project_limit
```

| Field | What it has |
|---|---|
| `event.name` | `project_limit.raised`, `project_limit.lowered` or `project_limit.refused` |
| `holos.project` | the project |
| `holos.limit.figure` | the limit, such as `requests.memory` |
| `holos.limit.from`, `holos.limit.to` | the limit before, and the one asked for |
| `holos.limit.maximum` | the maximum of the platform team |
| `holos.approver` | the ID in the console of the owner who raised it, never their email |
| `reason` | why a refused one is refused |

This needs holos-broker 0.30.0 or later, and a console that sends the limits.

## What is stopped

An owner of a project, or your platform team, stops one agent, one app or everything in
a project in the console. The broker writes the stops to the root as `spec.stops`, and
KRO writes them to the project's namespace as the annotation `holos.run/stops`. For a
project claimed in Git the broker writes the annotation itself. The policy
`holos-broker-enabled-capabilities` lets nobody else change it. The ConfigMap
`holos-stops` in the broker's namespace has what your team stopped in Git.
[Stops](stops.md) says how to stop something, what a stop does and what the logs have.

This needs holos-broker 0.32.0 or later, and a console that sends stops.

## The shares of a model budget

Your platform team sets what a project may spend on models in a day. An owner of the
project holds an app or an agent to a share of it. The broker writes the shares to the
root as `spec.modelShares`, and KRO writes them to the project's namespace as the
annotation `holos.run/model-shares`, each as a kind, a name and dollars for a day, such as
`Agent/helper/2.50`. For a project claimed in Git the broker writes the annotation itself.
The policy `holos-broker-enabled-capabilities` lets nobody else change it.

```bash
kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/model-shares}'
```

A share does not change the budget, which is in Git, and it cannot give a project more than
that. [Models through a gateway](project-capabilities.md#models-through-a-gateway) says how
the two hold a call.

The broker's log has a line for each share that is set, removed or refused:

```bash
kubectl -n holos-broker logs statefulset/holos-broker | grep model_share
```

| Field | What it has |
|---|---|
| `event.name` | `model_share.set`, `model_share.removed` or `model_share.refused` |
| `holos.project` | the project |
| `client.service.kind`, `client.service.name` | the app or the agent |
| `holos.model_share.from`, `holos.model_share.to` | the share before, and the one asked for, in dollars |
| `holos.approver` | the ID in the console of the owner who set it, never their email |
| `reason` | why a refused one is refused |

This needs holos-broker 0.33.0 or later, a cluster that names the component `model-budgets`,
and a console that sends the shares.

The console shows an owner the budget beside the shares, so that they see when the shares
add up to more. The broker reports it with what each project made: the dollars for a day,
and the address of the project's dashboard, where the cluster has
[dashboards](project-dashboards.md). It sends no number of what was spent. It reads both from
the ConfigMap `holos-broker-model-budgets`, which the render makes from
`capabilities.models`. This needs holos-broker 0.36.0 or later.

## What a release does

| When | What happens |
|---|---|
| At once | The broker deletes the RoleBindings that give the owners, editors and viewers access, the grant that lets the console write as the owners, and the project's `HolosAgent`. |
| Seconds later | KRO labels the namespace `console.holos.run/released=true`, and the admission policy `project-root-released` refuses every change a person makes in it. The broker then deletes each RoleBinding people made by hand, and only then reports the project as released. |
| During the hold | Workloads keep running. **Restore** on the project's page, which claims the project again, gives the members their access back. |
| When the hold ends | The broker deletes the root. The namespace goes with it, with everything in it. Then the broker deletes the Secret of the certificate of the project's static sites, with its private key, and reports the project as deleted. |

The policy refuses each create, update and delete, and `kubectl exec`,
`attach`, `port-forward` and `proxy`. It refuses a ServiceAccount token that
is not bound to a pod of the namespace, since a person may hold one. The
site's owners, the platform's controllers and the project's own running
workloads are let through.

**A RoleBinding made by hand does not come back** with **Restore**. The broker
deletes each one that names a person, a group or a ServiceAccount of another
namespace, also one that names a workload beside them. Give a workload a
RoleBinding of its own. The broker's log says what each one held:

```bash
kubectl -n holos-broker logs statefulset/holos-broker | grep 'made by hand'
```

**Not cut at a release:** the namespace's own ServiceAccounts, since the
workloads run as them. A person who made a token of one before the release can
still read what that ServiceAccount may, until the token expires or the
namespace is deleted.

**Change the hold** with `broker.claimPolicy.hold` in git. The new value
applies to later releases. A project that is already released keeps the
delete time it has:

```bash
kubectl get projectroots -o custom-columns=NAME:.metadata.name,RELEASED:.spec.releasedAt,DELETE:.spec.deleteAt
```

## Uninstall

After an uninstall, each project keeps running, unmanaged. Its root, its
namespace, its workloads and its owners' access stay. Nobody can claim,
release or change owners on the cluster through the console.

Do the steps in this order.

### 1. Settle the released projects

List the released projects with the last command above. Until step 4, the
broker still deletes a project whose hold ends, even after step 2. After the
uninstall, a released project stays locked: nothing gives its owners their
access back.

- **To keep one**, an owner chooses **Restore** on the project's page. Wait
  until its state is **Ready**.
- **To let one go**, wait for its hold, or delete its root after the
  uninstall (step 6).

### 2. Return the cluster to unmanaged

On the cluster's page in the console, under **Broker**, choose **Return to
unmanaged** and type the cluster's ID. The console revokes the broker and
cancels its tokens. It settles each claim and release that waits for the
broker, so none is left waiting. It deletes nothing on the cluster.

Do this first. If you remove the broker before it, claims wait for a broker
that does not answer.

### 3. Take the package out of git

Remove `holos-broker` from the cluster's `components`. Leave
`delegatedWrites`, `kro` and `console-project-root` as they are. The pin and
the `broker` values may stay.

```bash
holos/render.sh
```

Commit `holos/deploy/` whole: the render also changes `kro` and
`console-project-root`, so that KRO takes the broker's access out of each
project's namespace. Merge it, and wait until this finds no Application:

```bash
kubectl -n argocd get applications.argoproj.io holos-broker
```

**The broker still runs.** Argo CD removes the Application and leaves every
object it made.

### 4. Remove the broker

Stop the broker. Its volume, with its identity, goes with it:

```bash
kubectl -n holos-broker delete statefulset holos-broker
```

Check that each root is `ACTIVE`, and that no binding of the broker's is left
in a project's namespace:

```bash
kubectl get projectroots
kubectl get rolebindings -A --field-selector metadata.namespace!=holos-broker | grep holos-broker-seed
```

The second command must print nothing. KRO takes the bindings away within a
few minutes of the sync. Then delete the namespace:

```bash
kubectl delete namespace holos-broker
```

Delete the broker's rights and its admission policies:

```bash
kubectl delete clusterrolebinding holos-broker
kubectl delete clusterrole holos-broker holos-broker-seed
kubectl delete rolebinding,role -n holos-api holos-broker-capabilities
kubectl delete rolebinding,role -n istio-ingress holos-broker-sites-secrets
kubectl delete validatingadmissionpolicybinding holos-broker-adopt-label holos-broker-emergency-update holos-broker-enabled-capabilities holos-broker-namespace-label holos-broker-release-deletes holos-broker-sites-secrets
kubectl delete validatingadmissionpolicy holos-broker-adopt-label holos-broker-emergency-update holos-broker-enabled-capabilities holos-broker-namespace-label holos-broker-release-deletes holos-broker-sites-secrets
```

If you opted out of the emergency update, `kubectl` says that the two objects
named `holos-broker-emergency-update` are not found. On a cluster without the
Holos API it says the same of the two named `holos-broker-capabilities`, and
on one without static sites of the four named `holos-broker-sites-secrets`.
All are correct.

Delete the `ClaimPolicy` kind:

```bash
kubectl delete customresourcedefinition claimpolicies.console.holos.run
```

### 5. Know what is left

| Left on the cluster | Keep it or remove it |
|---|---|
| Each `ProjectRoot`, its namespace and what is in it | Keep it while the project runs. Step 6 removes one. |
| Each project's `HolosAgent` | Keep it: the agent has its own identity and still reports. It goes with the root. |
| `kro` and `console-project-root` | Keep them while a root exists. See the warning. |
| The ClusterRole and ClusterRoleBinding `project-root-broker-owners` | They belong to `console-project-root`. They name an account that no longer exists, so they give nobody a right. |
| `delegatedWrites` and the authenticator's Backends | Turn them off after the last root is gone, if nothing else uses them. |

**Warning.** Do not remove `kro`, `console-project-root` or the definition
`project-root` while a root exists. KRO holds a finalizer on each root, and
only KRO removes it. Without KRO or the definition, the delete of a root, and
of its namespace, hangs.

### 6. Delete a project by hand

In the console, a release on an unmanaged cluster deletes nothing on the
cluster. One of the site's owners, or a cluster admin, deletes the root. This
deletes the namespace and everything in it, with no hold. For a project named
`demo`:

```bash
kubectl delete projectroot demo
```

On a cluster with static sites, wait until the namespace is gone. Then delete
the Secret of its certificate, which cert-manager keeps:

```bash
kubectl -n istio-ingress delete secret sites-project-demo-tls
```

### Install it again

Follow Install from step 3, and issue a new token. The console asks an owner
of each project to confirm that the new broker takes the project over.

## Troubleshooting

Start with the broker's conditions, in The signal that it works. Each message
ends with what to do. If it is not enough, read the log:

```bash
kubectl -n holos-broker logs statefulset/holos-broker --tail=100
```

A new token means: issue one on the cluster's page and run its command, as in
Install, step 5.

### The broker does not enroll or connect

| Condition | Reason | What to check |
|---|---|---|
| `Enrolled` | `ProvisioningTokenMissing`, or `ProvisioningTokenInvalid` with "has no token" | Nobody applied a token yet. Issue one. |
| `Enrolled` | `ProvisioningTokenInvalid` with another message, `ProvisioningTokenExpired` | Issue a new token. |
| `Enrolled` | `ProvisioningFailed` | The console refused the broker. The token's entry on the cluster's page says why. See the next table. |
| `Enrolled` | `ClusterIdentityUnknown` | The broker cannot read the Namespace `kube-system`. Check the ClusterRole and the ClusterRoleBinding `holos-broker`. |
| `UplinkConnected` | `UplinkUnreachable` | Let the broker out on DNS and TCP 443, through each proxy and firewall. |
| `UplinkConnected` | `CAUntrusted`, `CertificateInvalid` | A TLS proxy presents its own certificate, or the pod's clock is wrong. |
| `UplinkConnected` | `UplinkUnauthorized`, `Revoked` | Someone cancelled the token or returned the cluster to unmanaged. If the broker must run, issue a new token. |
| `UplinkConnected` | `ConnectionLimit` | Another broker runs with this identity. Stop it. |
| `IdentityValid` | `IdentityExpiring` | Nothing. The console renews the identity. |
| `IdentityValid` | `RenewalFailed` | The console tries again within a day. If it fails again, issue a new token before the identity expires. |
| `IdentityValid` | `IdentityExpired`, `IdentityUnreadable` | Issue a new token. Projects keep running meanwhile. |
| `Records` | `BucketUnavailable` | Wait for the broker to connect. If it stays, read the log. |
| `Records` | `HandlerFailed` | The broker tries again. Read the log for the record it names. |
| `Records` | `UnknownRecordKind` | The console sent a kind that this release does not know. Update the broker's pin. |
| `ImagePinned` | `EmergencyUpdateInEffect`, `EmergencyUpdateDeclined` | Pin the release the update names, or a later one. |
| `ImagePinned` | `EmergencyUpdateRefused` | The message says why. If you did not expect an update, tell Holos. |
| `ImagePinned` | `ImageNotPinned` | Set the image to git's pin, with the command in The emergency update. |
| `ImagePinned` | `StatefulSetUnreadable` | The broker tries again. Read the log. |
| `Publishing` | `PublishDenied` | The allowlist denied a message. The log names the message and the rule. Check your `publishRule`. If you have none, tell Holos. |
| `Publishing` | `PublishRuleInvalid` | Your `publishRule` does not compile, so nothing is sent. Correct it in git. |
| `CapabilitiesReported` | `CapabilitiesUnreadable` | Check the Role and the RoleBinding `holos-broker-capabilities` in the namespace `holos-api`. |
| `CapabilitiesReported` | `CapabilitiesNotSent` | Look at `UplinkConnected` and `Publishing` first. The broker sends them once the uplink is back. |

What the cluster's page says when the console refused the broker:

| The page says | What to do |
|---|---|
| Another cluster's token | The token names another cluster. Issue one on this cluster's page. |
| Another cluster's broker | You ran the command on the wrong cluster. Run it on the one that enrolled first. If you rebuilt the cluster, return it to unmanaged first, then issue a new token. |
| Cluster deleted | Register the cluster again, then issue a new token. |
| Token already spent, Token expired, Another broker used it first, Broker identity changed | Issue a new token. |
| Broker key already used | The broker's volume holds a revoked key. Delete the StatefulSet: Argo CD makes it again with a new volume. Then issue a new token. |

### A claim or a release does not finish

The project's page in the console says why under **Clusters**. The first
column is the name of the reason in the API and in the broker's reports:

| Reason | The page says | What to check |
|---|---|---|
| `POLICY_DOMAIN` | The cluster's claim policy does not allow your email domain. | The person is in neither `allowedDomains` nor `allowedEmails`. |
| `POLICY_ADDRESS` | The cluster's claim policy does not list your email address. | The person is not in `allowedEmails`. A cluster with an empty policy allows nobody. |
| `POLICY_CAP_PER_PERSON` | You hold as many projects on the cluster as its claim policy allows one person. | Raise `maxProjectsPerPerson` in git, or release a project. |
| `POLICY_CAP_PER_CLUSTER` | The cluster holds as many projects as its claim policy allows. | Raise `maxProjects` in git, or release a project. |
| `NAME_RESERVED` | The cluster's platform reserves the project's ID. | The platform keeps the name, or a root of the name belongs to another person. Claim a project with another ID. |
| `BROKER_ENROLLED` | A broker enrolled on the cluster. | The project was on the cluster before the broker. An owner of the project confirms the hand over, or declines it. |
| `ADOPTION_PROOF_MISSING` | A namespace with the project's ID exists on the cluster, and nothing in it proves that it is yours. | Its owner runs the command below and confirms again. |
| `NAMESPACE_NOT_ADOPTABLE` | A namespace with the project's ID exists on the cluster, and the broker may not take it over. | Argo CD, KRO or the platform keeps the namespace. Use another ID. |
| `ROOT_NOT_READY` | The broker made the project's root, and the namespace is not ready yet. | KRO is still making the namespace, or cannot. KRO's own words are on the root and in the broker's log. See below. |
| `BROKER_REFUSED` | The cluster's broker refused the request. | The broker's log says why. |
| `CLUSTER_UNMANAGED` | A Cluster Admin returned the cluster to unmanaged. | Enroll a broker to manage it again. |
| `RELEASED_BY_USER` | Released by a person. | Nothing. |

**A release stays Releasing** when KRO did not label the namespace as released.
The broker's log then says that the namespace `is not marked`. Look at the
root's conditions with `kubectl describe projectroot <project>`. The broker
tries again by itself.

After you change the policy, the broker checks the claim again when the
console next sends it, which takes a few minutes. If the claim stays refused,
choose **Retry hand over** on the project's page.

The proof of an adoption, for a project `demo` on the cluster `prod-1`, run
by someone who may write in the namespace:

```bash
kubectl create configmap holos-project-adoption -n demo --from-literal=placement=projects/demo/placements/prod-1
```

When a root stays short of `ACTIVE`, check that its definition is installed,
and read what KRO says of the root:

```bash
kubectl get resourcegraphdefinition project-root
```

```bash
kubectl get projectroot demo -o jsonpath='{.status.conditions}' | jq .
```
