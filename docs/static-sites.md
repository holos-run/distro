---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Static sites

This page is for a platform owner. It says what static sites need on a cluster, how
to turn them on in Git, how to say who may have them, and how to take them away.

A static site is an HTML page, or a folder of pages with their styles, scripts and
images, at `https://<site>.<project>.sites.<ingress domain>`. A person signs in to
open one. The project's owners and editors publish, its members open every site, and
a site can name more people by email.

A policy that you add to the gateway can also limit the source addresses that sites
open from. The gateway checks the address before the sign-in, so a person at any other
address gets a 403 with a request ID and no login page, also when the site is shared
with them. So does Claude in a cloud whose addresses are not on your list. [Read the
request log](public-names.md#5-read-the-request-log) says how to find the address and
its BGP prefix from the ID.

The distro has no program that serves sites. It makes the network and the rights
around one, and the program is a component that you add:

| Part | Who has it |
| --- | --- |
| The program that signs people in, wakes a site and takes its files | the package `packages.holos.run/actors` |
| The kind `StaticSite`, the web server and the instructions for people and agents | the package `packages.holos.run/static-sites` |
| The zone, the certificates, the routes and the rights in each project | the distro (`HolosAPI.staticSites`, [`holos/components/holos-api.cue`](../holos/components/holos-api.cue)) |

The distro asks only for the names in `siteServer`, below. Static sites is the free
capability. Any other needs a subscription
([What is free](install-packages.md#what-is-free)).

## What the cluster needs first

- The Holos API (`holosAPI.enabled`), which has the kind `Capability`
  ([Packages](packages.md)).
- Substrate and its shim (`substrate`, `substrate-shim`), and the claims' atespaces
  made by Atespace records alone (`holosController.atespacesOnly`).
- KRO (`kro`), for the package `static-sites`.
- A DNS answer for every name under the ingress domain, at any depth. A DNS wildcard
  covers names of more than one label, so a `*.<ingress domain>` record is enough.

`cue vet` refuses a cluster that sets `siteServer` without one of the first two, and
names what is missing. It needs no Quay: the packages name public images.

## Turn them on

The components are your own, so they go where [Packages](packages.md#where-the-files-go)
says.

1. Pin `packages.holos.run/artifacts` and the packages that it names, and call it once.
   Add the components `actors` and `static-sites`, which each take their TaskSet of it
   ([Take several packages at once](packages.md#take-several-packages-at-once)).
2. Give the two components a place in the registry, in a file of package holos:

   ```cue
   site: registry: actors: {priority: "optional", after: "holos-api"}
   site: registry: "static-sites": {priority: "optional", after: "actors"}
   ```

3. Name both in the cluster's `components`.
4. Say who serves the sites, in the cluster's entry. `platform.siteServer` of the
   package `actors` has the names:

   ```cue
   providers: holosAPI: siteServer: {
   	namespace:      "actors"
   	serviceAccount: "actors"
   	service:        "actors-gate"
   	actorHosts: ["actor-*"]
   }
   ```

5. Offer them, in the entry `static-sites` of `providers: holosAPI: capabilities`. It
   needs instructions and resources, since the Holos API does not know the kind.
   `platform.capabilities["static-sites"]` of the package `static-sites` has both.
   Add who may use it, and a `contact`.

6. Let KRO make the kind, with `platform.kro` of the package `static-sites`
   (`KRO`, [`holos/components/kro.cue`](../holos/components/kro.cue)). Write it below
   `components/`, beside the call, so that it follows the package when you
   [turn it off](packages.md#turn-one-package-off):

   ```cue
   if Takes["static-sites"] {
   	KRO: artifacts.#MetaPackage.components."static-sites".platform.kro
   }
   ```

7. Let the program read the sizes of the saved sites, so that the console can show them.
   Its component copies the key, which lists Substrate's bucket and reads no object:

   ```cue
   if Takes.actors {
   	holos: spec: tasks: {
   		_Artifacts.taskSets.actors.spec.tasks
   		(#SnapshotsKeyTasks & {namespace: "actors"}).tasks
   	}
   }
   ```

   Without it, the sites work, and the console says that it cannot read the size.
8. Render, commit and push.

The distro then makes this for the program:

| What | Where |
| --- | --- |
| The listener `sites` for `signin.sites.<ingress domain>`, with its certificate | `istio-ingress` |
| For each project, the ListenerSet and Certificate `sites-project-<project>` for `*.<project>.sites.<ingress domain>` | `istio-ingress` |
| For each project, the HTTPRoute `sites-<project>` to `service` | `namespace` of `siteServer` |
| For each project, the program as an editor of its atespace, where a site's actor runs | `ate-system` |
| A place on the list of Substrate's router | `ate-system` |
| For each claim, a rule that keeps `actorHosts` off Substrate's shim | `substrate-shim` |

A project claimed through the console has the same, which KRO makes from its
`ProjectRoot`, on a cluster that names `console-project-root`. One
`CertificateRequestPolicy`, `sites-console-projects`, approves the certificate of
every such project. A claim has its own.

The program brings its own Keycloak client, and a DENY rule for `actorHosts` on the
shim's Gateway. The package `actors` has both.

The labels `sites` and `signin` are reserved: no claim on any cluster can take either
name.

## Check that they work

```bash
kubectl get capabilities -n holos-api
```

`READY` is `True` when every check passes. Until then the message says which does not.
Then, as an owner or an editor of a project, add the cluster's connector to Claude
Code and sign in with `/mcp`:

```bash
claude mcp add --transport http holos https://holos-api.<ingress domain>/mcp
```

Ask Claude to publish a one-page site named `install-check` in the project. Open its
address in a browser, then in a private window as a person with no role in the
project, who must be refused. Then ask Claude to delete the site.

## Limit them to some projects

By default every project on the cluster can publish. These fields of the capability
change that:

| Field | What it does |
| --- | --- |
| `access` | `"Open"`, every project, unless set. `"Limited"`, the projects in `projects`. `"Withdrawn"`, none. |
| `projects` | the IDs of the projects, only with `"Limited"`. An empty list is no project. |
| `enabledByDefault` | `true` unless set. With `false`, only the projects in `enabledProjects` have it. |
| `enabledProjects` | the IDs of the projects you turn it on for, only with `enabledByDefault: false`. An owner of a project can also [enable it in the console](platform-broker.md#what-the-projects-owners-enabled). It makes nothing available to a project that `access` leaves out. |

```cue
providers: holosAPI: capabilities: "static-sites": {
	access: "Limited"
	projects: ["<project>"]
}
```

A project that loses static sites keeps the sites it has. They stay up, and people can
open and delete them. A publish is refused, and the refusal names the reason, the
`contact` and the next step.

## Turn them off

Set `access: "Withdrawn"` on the capability to stop new sites and publishes, and keep
the entry. Remove the entry when no project has a site.

One field in the call of the metapackage leaves the package `static-sites` out of the
render ([Turn one package off](packages.md#turn-one-package-off)). It is for a cluster
with no site. What happens to sites that exist is not tested.

Before you remove `siteServer` and the two components, delete the sites. Without them
the sites' addresses, and the program's right to their actors, are gone, and nothing
takes the actors away.

KRO then takes the objects of each `ProjectRoot` away. Look that each is `ACTIVE`
again:

```bash
kubectl get projectroots
```

Two things stay, and are taken away by hand: the definition of the kind, and the
Secrets of the certificates in the ingress Gateway's namespace, which cert-manager
keeps with their private keys.
