---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Static sites

This page is for a platform owner. It says what static sites need on a
cluster, how to turn them on in Git, how to see that they work before anyone
publishes, and how to publish a test site and open it. It is part of the
Static_Sites planning project.

A static site is an HTML page, or a whole folder of pages with their styles,
scripts and images, that Claude publishes through the cluster's
Holos API, at `https://<site>.<project>.sites.<ingress domain>`. The project's
owners and editors publish, all its members open every site, and a site can
name more people by email, for good or until a time. Once a cluster offers static sites, every project
claimed in Git on it has them (`holos/projects/`), with no step of its own. A
project claimed through the console has them too, from its `ProjectRoot`.

Installing and offering are two settings:

| Setting | Where | What it does |
| --- | --- | --- |
| Install | `holosAPI.staticSites` in `holos/pins/<cluster>.cue` | Makes the zone, the rights, the key and the server's flags |
| Offer | `providers: holosAPI: capabilities: "static-sites": {}` in `holos/clusters.cue` | Renders the `Capability` object `static-sites`, without which nobody can create or publish a site |

Both can go in one commit. The render refuses an offer that nothing installs.

A site directory can bring a server of its own in place of holos-api's
([sites.md](sites.md#a-sites-own-server-of-static-sites)). This page is about
holos-api's.

## What the cluster needs first

- holos-api (`holosAPI.enabled`), which has the sign-in gate. Its component is in the private site directory
  (`docs/sites.md`, A site's own component).
- Substrate and its shim (`substrate`, `substrate-shim`), and the claims'
  atespaces made by Atespace records alone (`holosController.atespacesOnly`).
- Quay on the cluster. The repository `holos-api/static-site-server` is there
  as soon as the cluster pins holos-api. It is public, since Substrate's
  workers pull an actor's image with no credential.
- A DNS answer for every name under the ingress domain, at any depth. A
  cluster whose `*.<ingress domain>` record points at the ingress Gateway has
  it, since a DNS wildcard covers names of more than one label.

The render refuses `holosAPI.staticSites` where one of the first two is
missing, and names what is.

## Turn them on

1. Push both images from one clean checkout of holos-run/holos-api, with the
   push robot's credential (`holos/README.md`, holos-api). Each command prints
   a version and a digest:

   ```bash
   REGISTRY=<quay host>/holos-api make image-push
   REGISTRY=<quay host>/holos-api make static-site-server-image-push
   ```

2. In the site directory, vendor the commit's `config/`:

   ```bash
   cue/components/holos-api/vendor.sh <holos-api clone> <commit>
   ```

3. In `holos/pins/<cluster>.cue`, set `config`, `version` and `digest` of
   `holosAPI`, and add the site server's image:

   ```cue
   staticSites: {
       version: "<version>"
       digest:  "<digest>"
   }
   ```

4. In `holos/clusters.cue`, offer them on the cluster:

   ```cue
   providers: holosAPI: capabilities: "static-sites": contact: "<who to ask>"
   ```

5. Render, commit and merge the distro. Then render the site's own component
   with the merged commit, commit and merge that too
   (`render/render-site --distro <distro checkout>` in the site directory).

What appears on the cluster:

| What | Where |
| --- | --- |
| The listener `sites` for `signin.sites.<ingress domain>`, with its certificate | `istio-ingress` |
| For each claim, the ListenerSet and Certificate `sites-project-<claim>` for `*.<claim>.sites.<ingress domain>` | `istio-ingress` |
| For each claim, the HTTPRoute `sites-<claim>` to the sign-in gate | `holos-api` |
| For each claim, holos-api as an editor of its atespace, where a site's actor runs | `ate-system`, the claim's Atespace |
| The verbs on `staticsites` in the API's roles, which every claim's owners, editors and viewers hold | the ClusterRoles `holos-api-*` |
| The sign-in gate, with its Keycloak client | the Service `holos-api-actors` and the Client `holos-api-gate`, in `holos-api` |
| The key holos-api sends a page with | the Secret `holos-api-site-key`, in `holos-api` |
| The Capability `static-sites` | `holos-api` |

A project claimed through the console has the same ListenerSet, Certificate and
HTTPRoute, and an Atespace, under the same names. KRO makes them from the
project's `ProjectRoot`, on a cluster that names `console-project-root`. Two
things differ from a claim:

- One `CertificateRequestPolicy`, `sites-console-projects`, approves the
  wildcard certificate of every console project. A claim has its own.
- The atespace has no listener and no route on Substrate's shim, and no pod of
  the project can use Substrate's API. A site is reached through the sign-in
  gate alone.

A released project keeps all of it until its root is deleted. Then KRO deletes
the namespace first, so that holos-api can still delete the sites' actors, and
then the atespace. cert-manager keeps the Secret of the project's certificate,
`sites-project-<project>-tls`, so the platform broker deletes it once the
namespace is gone.

holos-api becomes an editor of every claim's atespace, since it makes a site's
actor there.

The labels `sites` and `signin` are reserved: no claim on any cluster can take
either name.

## How the console shows them

The `Capability` object says how the Holos console shows what a project made.
For static sites the distro gives it both parts, so a cluster has nothing to
set (`HolosAPI.capabilities` in `holos/components/holos-api.cue`):

- `lists` has one table of the project's sites: the name and the address, the
  state, who published it and when, and how many people it is shared with, for
  good and for a time.
- `forms` has one form, **Share a site**, with one input for email addresses. It
  sets `spec.viewers`.

Each column and each input names one field of the `StaticSite`, such as
`status.page.publisher`. The API server takes a path that names no field, and
the console then shows nothing there. The render tests check each path against
the definition. To show other columns on a cluster, set the whole list on the
capability in `holos/clusters.cue`.

## Check that they work

```bash
kubectl get capabilities -n holos-api
```

`READY` is `True` when every check passes. Until then the message says which
does not, and holos-api looks again every 30 seconds. `ENFORCED` is `True` when
the limits below hold. A new certificate can
take a minute.

```bash
kubectl describe capability static-sites -n holos-api
```

Once both are `True`, holos-api looks every 5 minutes. It checks the projects
that have a route `sites-<claim>`, so a claim that has not synced is not in the
count the message gives. When the capability is limited to a list, it checks
only the projects on the list.

| Condition | What it checks | When it is `False` |
| --- | --- | --- |
| `ZoneReady` | the sign-in host, and one host of each project, answer by HTTPS | Look at the claim's Certificate and ListenerSet `sites-project-<claim>` in `istio-ingress`, and its HTTPRoute `sites-<claim>` in `holos-api`. An unknown host is DNS. |
| `ImageReady` | the site server's image can be pulled with no credential | Push the image of the pinned digest, and check that the repository is public. |
| `SubstrateReady` | Substrate answers, and lets holos-api into each project's atespace | Look at the claim's Atespace in `ate-system`: its editors must name holos-api. |
| `ResourcesServed` | the cluster serves the kind `staticsites` | Sync the component `holos-api`, whose CRDs include it. |
| `Enforced` | the admission policy `api-holos-run-writers` lets only holos-api write a site | Sync the component `holos-api`. This one does not change `READY`. |
| `ProjectsFound` | each project ID you listed is a project on the cluster | Correct the IDs that the message names. This one does not change `READY`. |

A project whose address does not answer yet makes `Ready` `False`, and stops
no other project from publishing.

No site can be reached around the gate, by the per-actor names of Substrate's
shim. The shim's Gateway refuses the actors' names whoever asks, and this
prints them, `site-*`:

```bash
kubectl get authorizationpolicy holos-api-actors-deny -n substrate-shim -o jsonpath='{.spec.rules[*].to[*].operation.hosts}{"\n"}'
```

## Publish a test site

Do this as an owner or an editor of a project, on a computer that reaches the
cluster and trusts its certificates.

1. Add the cluster's connector to Claude Code, and sign in with `/mcp`:

   ```bash
   claude mcp add --transport http holos https://holos-api.<ingress domain>/mcp
   ```

2. Ask Claude:

   > Make a one-page HTML file that says hello, and publish it as the static
   > site `install-check` in the project `<project>`.

   Claude answers with
   `https://install-check.<project>.sites.<ingress domain>`.

3. Open the address in a browser. It asks you to sign in once, and shows the
   page.
4. Open it again after ten minutes. The site's actor sleeps after five minutes
   with no reader, and the page takes a moment to appear while it wakes.
5. Open it in a private window as a person with no role in the project. The
   page is refused.
6. Ask Claude to delete the static site `install-check`.

## What a site can have

| Limit | Value |
| --- | --- |
| Files | 1000, with an `index.html` among them |
| Size of the files, together and unpacked | 10 MiB |

Claude sends the files as they are or as one zip file, such as one that a person
got from a design tool. Zip a folder and give it to Claude, and ask for a site of
it. A zip file with a password, a symbolic link or a path that leaves the site is
refused.

A page loads the other files of its site by a path relative to its own, such as
`assets/app.js`. An upload that loads one by a path from the root, such as
`/assets/app.js`, is refused, and the message names the file and the path to use.
A build tool can have a setting for this: Vite takes `--base=./`. Links between
the pages work either way.

These do not work in a page, since it is isolated from the reader's sign-in:

- web workers and service workers
- an app that takes its route from the path of the address. Use hash routes, such
  as `#/reports`
- the site's icon in the browser's tab

### How a page gets its files

An isolated page sends no sign-in with what it loads. So holos-api shows a page
of a site with more than one file below a temporary address, with a random part
of 128 bits that stands for the reader and that one site. Each file is still
checked against the reader's role and the site's list. The temporary address
ends 10 minutes after the reader last had the tab in front of them, or when they
sign out.

**Until then, whoever has that address can read the files of that site.** It does
not show in the browser's address bar, holos-api does not log it, and the page
does not send it to another service as a referrer. The scripts of the page can
read it. If you log the requests of the ingress Gateway, leave out the paths under
`/.holos/open/`.

### Share a site for a limited time

An owner or an editor asks Claude to share a site with a person by email, such as
"share this with noor@example.com until Friday". The end is optional. Without one,
the person can open the site until somebody removes them. To change the end,
share the site with the same person again. A share with no end then makes the
access lasting.

holos-api compares the end with its clock at each request, so the access ends on
time, for a page that is open too. What the browser shows already stays until the
reader leaves it or loads it again. The person then gets "This site is not shared
with you". Ask Claude who can open the site to see each person and when their
access ends.

A platform owner with no role in the project gives themselves access in the same
way, and decides for how long.

An end is for a person on a site's own list. A role in the project has none.

### A site that grows

A site of at most 1 MiB and 100 files runs in a small actor. One that grows past
that moves to a larger actor on its next publish, and readers have the old
version until the new one is stored. A site does not move back. The larger actor
takes 192 MiB of memory while it is awake, and the small one 128 MiB.

## Limit them to some projects

By default every project on the cluster can publish. These fields of the
capability in `holos/clusters.cue` change that:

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

A project that loses static sites keeps the sites it has. They stay up, and
people can open, list and delete them and remove a viewer. A publish and one
more viewer are refused, and the refusal names the reason, the `contact` and the
next step. Any member of a project can ask Claude which capabilities the project
may use.

## Let pages keep data

A page is isolated: its scripts run, but it keeps nothing in the reader's
browser. A page that remembers a filter, or a few pages that work together,
need more. Name their project in `holos/clusters.cue`, or give `["*"]` for every
project on the cluster:

```cue
providers: holosAPI: sitePageData: ["<project>"]
```

Then render and merge the site's own component too, as in step 5 of Turn them
on. The list is the platform owner's alone. The console and the Holos API do not
change it.

| A page can use | Who shares it |
| --- | --- |
| `localStorage`, up to 1 MiB | the pages of the one site |
| `sessionStorage`, up to 1 MiB | the pages of the one site, in one tab |
| `document.cookie`, up to 4 KB in all | every site of the project |

A page of one project never reads or changes the data of another project, and it
sets no cookie for your domain or your other services. It is still isolated: an
outer page that holos-api serves keeps the data for it. So IndexedDB, the
browser's cache and service workers do not work, and a cookie's `Domain` and
`Path` have no effect.

Every site of the project can read and change the cookies the project shares, so
use one project for sites whose authors trust one another. The data stays in
each reader's browser. Holos does not receive it.

Take a project off the list, and its pages keep nothing again. What a browser
kept already stays there, unread, until the reader clears it.

## Turn them off

Set `access: "Withdrawn"` on the capability to stop new sites and publishes,
and keep the entry. The sites there stay up as above. Remove the entry when no
project has a site.

Before you remove `holosAPI.staticSites`, delete the sites: without it their
addresses, and the server's right to their actors, are gone, and nothing takes
the actors away. Remove `forms` and `deletes` of `holosAPI`,
`providers.holosAPI.sitePageData` and `publicNames.upload` with it, and pin a
Holos API that takes none of their flags. The console's forms and deletes of
other kinds stay on.

KRO then takes the four objects of each `ProjectRoot` away, which it may still
delete and no longer write. Look that each is `ACTIVE` again:

```bash
kubectl get projectroots
```

Two things stay, and are taken away by hand:

- **The definition of the kind.** Argo CD does not prune it, and shows
  `holos-api` as out of sync while it is there, which holds the components after
  it. Once `kubectl get staticsites -A` lists none, delete it with
  `kubectl delete crd staticsites.api.holos.run`.
- **The Secrets of the certificates** in the ingress Gateway's namespace, which
  cert-manager keeps with their private keys.
