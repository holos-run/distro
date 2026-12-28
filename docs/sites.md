# A site of your own

This guide is for a fork that runs clusters at a site of its own: a few
hosts, a network and a resolver, as the garage is for holos-run/distro. It
says where the site's real values go, how to render and build with them, and
what a fork commits, so that a public fork does not publish its network.

A site's values are its addresses, its domains, its owners and its Ceph
cluster: `sites.<name>` and the site's clusters in
[`holos/clusters.cue`](../holos/clusters.cue), and each cluster's
`talosvm.json`. They do not go in the fork. The public CUE holds the site and
its clusters with example values as defaults, and the real values are in a
site directory, kept outside the checkout, in a private repository of its
own. The garage works this way: its site directory is a private repository,
and its clusters move their values out of `holos/clusters.cue` one at a time.

## The site directory

A site directory is laid out as the garage's is:

```
<site directory>/
  cue/                         CUE files, and what they embed, which cmd/render adds to holos/
    cue.mod/                   the CUE modules the site pins, if any: module.cue, holos.sum, holos.keys
    site.cue                   site: clusters: [...], and the site's values
    <cluster>.cue              a cluster's own values
    pins/<cluster>.cue         the pins of a cluster the module does not have
  distro.commit                the one distro commit the site renders with
  deploy/clusters/<cluster>/   the render of the site's own components, or of a cluster it owns
  network.json                 the site's node network, which talosvm reads
  clusters/<cluster>/
    talosvm.json               the cluster's talosvm config
    systemd/...                drop-ins, such as etcd-snapshot@<cluster>.service.d
```

- **`cue/`** holds files laid out as the module in `holos/` is: CUE files of
  package holos at its root, a file of package pins at
  `cue/pins/<cluster>.cue`, and the files that CUE embeds beside the CUE that
  embeds them, such as a text, a public key, a dashboard's JSON or a claim's
  own manifests in `cue/projects/<name>/`. `cmd/render` takes every regular
  file under `cue/`, at any depth and of any name. It leaves out only a
  `README.md`, and says so, but in a component of the site's own,
  `cue/components/<name>/`, which it takes whole ([A site's own
  component](#a-sites-own-component)). A file it cannot take, such as a link,
  stops the render and is named, so no file is missing from a render without
  a word. A site's file adds to the module and never replaces one of its
  files: a path the module already has is refused, and so is anything under
  `deploy/` (`cmd/render/main.go`, A site directory). The one exception is
  `cue.mod/`, which holds three files and nothing else ([The CUE modules a site
  pins](#the-cue-modules-a-site-pins)).
- **`site: clusters`** names the clusters whose values the site sets, in a
  file of package holos. Each must be a cluster of the platform, defined in
  the module or in the site's own files, and a site that names none is
  refused:

  ```cue
  site: clusters: ["alpha"]
  ```

- **`cue/pins/<cluster>.cue`** is for a cluster the module does not have,
  one the site's files define. A cluster in the public `holos/clusters.cue`
  has its pins in `holos/pins/<cluster>.cue` already, which the site cannot
  replace. Every cluster needs a file of pins, and every file of pins a
  cluster (`pinFiles`, `holos/clusters.cue`).
- **`distro.commit`** is the full hash of the one distro commit the site
  renders with ([The distro commit a site pins](#the-distro-commit-a-site-pins)).
  Only a site whose clusters the render worker renders needs it.
- **`network.json`** is the node network of every Proxmox cluster of the
  site: `nodeSubnet`, `gateway`, `nameserver` and the `reservations` no node
  may take, such as the ingress Gateways' addresses. Its format and checks are
  in [The site's node network](../providers/talos/README.md#the-sites-node-network).
- **`clusters/<cluster>/talosvm.json`** is the cluster's config for
  `talosvm`, its Talos version, sizes and first address
  ([Config](../providers/talos/README.md#config)), and
  **`clusters/<cluster>/systemd/`** holds the cluster's systemd drop-ins,
  such as the etcd snapshot timer's
  ([etcd snapshots](../providers/talos/README.md#etcd-snapshots)).

The site directory must be outside the fork's checkout: `cmd/render` refuses
a site directory in the git checkout, or one whose `cue/` is, links resolved.

[`examples/site/`](../examples/site/) is a complete site directory with
example values, which sets those of `estuary`, the example cluster: copy it
out of the clone and put your site's values in place of its examples. Its
README says how to render and build with it, and the rendertest
`TestExampleSite` renders it on every pull request, so it stays in step with
the public CUE.

## Adding a site and its clusters

1. **Add the site and its clusters to the public CUE**, in
   `holos/clusters.cue`, as [Clusters](../holos/README.md#clusters) and
   [Adding a
   cluster](../holos/README.md#adding-a-cluster) say, with every value the
   site sets written as a default that is an example value: an address in
   RFC 5737's documentation networks, `192.0.2.0/24`, `198.51.100.0/24` and
   `203.0.113.0/24`, a name under `example.com`, `example.net`,
   `example.org` or the TLDs `.example` and `.test` (RFC 2606), and a UUID
   whose first twelve hex digits are zero, such as the nil UUID, since no RFC
   reserves UUIDs for examples (`internal/examplevalue`). A default is
   `*<default> | <type>`. A list takes its default as a whole list, so the
   site's list replaces it. A struct, such as `owners`, adds the site's keys to
   the default's unless the default is closed, so close it:

   ```cue
   sites: acme: {
   	privateDomain: *"acme.example" | string
   	emailDomain:   *"example.com" | string
   	owners: *close({"admin@example.com": {firstName: "Sample", lastName: "Admin"}}) | {}
   	dns: forward: resolvers: *["192.0.2.53"] | [...string]
   	ceph: {
   		fsid:     *"00000000-0000-0000-0000-000000000000" | string
   		monitors: *["192.0.2.1:6789"] | [...string]
   	}
   }

   clusters: alpha: {
   	site:   sites.acme
   	source: {
   		repoURL:        fork.repoURL
   		targetRevision: *fork.targetRevision | "main"
   		signingKeys: {}
   	}
   	storage: ceph: {pool: "alpha-rbd", user: "alpha"}
   	registry: quay: {}
   	ingress: loadBalancer: {
   		start: *"192.0.2.30" | string
   		stop:  *"192.0.2.33" | string
   	}
   	serviceAccountIssuer: *"https://192.0.2.50:6443" | string
   	apiServer: address:   *"192.0.2.50" | string
   }
   ```

   Its pins go in `holos/pins/alpha.cue`, a copy of another cluster's with
   the name changed ([Adding a
   cluster](../holos/README.md#adding-a-cluster), step 2). `source` is where
   the cluster's Argo CD syncs from. A fork's own cluster follows the fork,
   not `upstream`, which is holos-run/distro's `main` with the garage's
   signing keys: `fork.repoURL` is the fork's repository, from
   `holos/fork.cue`, which a fork commits (`fork` and `#Source`,
   `holos/argocd.cue`), and `signingKeys: {}` checks no signature, as
   tidepool does in a fork. `holos/render.sh` renders the cluster with the
   examples, so the fork's committed render holds no value of the site.

2. **Set the real values in the site directory**, in `cue/`, with
   `site: clusters`:

   ```cue
   package holos

   site: clusters: ["alpha"]

   sites: acme: {
   	privateDomain: "<private domain>"
   	emailDomain:   "<email domain>"
   	owners: "<your email>": {firstName: "<first>", lastName: "<last>"}
   	dns: forward: resolvers: ["<resolver address>"]
   	ceph: {fsid: "<fsid>", monitors: ["<monitor address>:6789"]}
   }

   clusters: alpha: {
   	ingress: loadBalancer: {start: "<first gateway address>", stop: "<last gateway address>"}
   	serviceAccountIssuer: "https://<control plane address>:6443"
   	apiServer: address:   "<control plane address>"
   }
   ```

   and the node network and the cluster's config in `network.json` and
   `clusters/alpha/talosvm.json`.

3. **Render with the site directory**, from the fork's root, into a
   directory outside the checkout:

   ```sh
   go run ./cmd/render --site-dir <site directory> --out <render directory>
   ```

   `HOLOS_SITE_DIR` names the site directory when `--site-dir` is not
   given, and `--out` is required either way: with `HOLOS_SITE_DIR` set, a
   bare `go run ./cmd/render` fails with `--site-dir needs --out`, so unset
   it for a plain render into `holos/deploy/`. `holos/render.sh` does not
   read it. `cmd/render` copies the module, all of
   `holos/` but `deploy/`, to a temporary directory, adds the site's
   files there, and renders only the site's clusters, into
   `<render directory>/clusters/<cluster>/`. It writes nothing into the
   checkout. `--out` may be absent or empty; it is refused when it is in the
   checkout, holds the checkout or a link, or is not empty and not a
   previous render.

   After the render it fails when a file of a site's cluster still holds an
   example value, an RFC 5737 or RFC 3849 address, an RFC 2606 name or an
   example UUID, and names the file and the line: a value the site left out
   renders as the example. It cannot find a default that is not an example
   value, so check those by hand. It does not
   read a CustomResourceDefinition, or a name under `.invalid` or
   `.localhost` (`cmd/render/main.go`, A site directory;
   [Render](../holos/README.md#render)).

4. **Know where the render can deploy from.** A public fork cannot deploy
   its site's values from git. What a public fork commits is the render with
   the example values; a cluster that synced it from git would run with
   them. Deploying the site's render as an artifact, outside git, takes the
   render worker and a cluster that promotes from artifacts
   ([What the fork commits](#what-the-fork-commits), below). [Adding a cluster](../holos/README.md#adding-a-cluster) renders
   with `render.sh`, merges and syncs from git, so its steps 3 and on deploy
   your site's values only from a private fork.

5. **Build the cluster with the site directory.** `talosvm` reads
   `network.json` and `clusters/<cluster>/talosvm.json` from the directory
   `-site-dir` names, or else `HOLOS_SITE_DIR`, and refuses to build or
   restart a Proxmox cluster without one. It also needs `PROXMOX_URL`,
   `PROXMOX_TOKEN_ID` and `PROXMOX_TOKEN_SECRET` in the environment, and the
   Proxmox cluster's CA in a file ([Credentials and the
   CA](../providers/proxmox/README.md#credentials-and-the-ca)):

   ```sh
   HOLOS_SITE_DIR=<site directory> go run ./providers/talos/cmd/talosvm create -cluster alpha -dry-run
   ```

   The rest of the cluster's steps are [Adding a
   cluster](../holos/README.md#adding-a-cluster) and [Bringing a cluster
   up](../providers/talos/README.md#bringing-a-cluster-up).
   After a change to the site directory,
   `HOLOS_SITE_DIR=<site directory> go test ./providers/talos/...` checks
   every cluster's `talosvm.json` against `network.json` and each other's
   addresses.

## The distro commit a site pins

The render worker renders a cluster of a site at a pair of commits, a site
commit and a distro commit, and the site commit names the other: its file
`distro.commit`, at the root of the site directory, holds one full commit hash
and a newline, and nothing else.

```sh
git -C <fork checkout> rev-parse origin/main > <site directory>/distro.commit
```

So a push to the distro changes no cluster of the site. The site takes a
distro change when a commit of its own moves the pin, and with that commit
come the site's own renders made with that distro commit. The pair that a
review and a check read is the pair that deploys.

Move the pin often, with a scheduled job in the site's repository that sets it
to the head of the distro's `main` and renders. A fix of the distro reaches the
site's clusters only with the pin, and nothing else says that one is waiting.
That job runs the distro's code, so give it no credential that can merge.

promote refuses a pair whose distro commit is not the pin of its site commit,
and a site commit with no pin (`site-pin`, `cmd/promote/sitepin.go`). It never
falls back to the distro's `main`. The gate runs in `promote check-source`,
before any code of the commit runs, and again with the render. The pinned
commit must also be signed and on the first-parent line of the distro's `main`,
as every distro commit must.

**Check a pin before you run its code.** GitHub serves a commit of a
stranger's fork by its hash from the repository it was forked from, so a hash
that GitHub gives you is not a hash of the distro's `main`. A script that
checks out the pin fetches the distro's `main` alone, and refuses a pin that is
not on its first-parent line:

```sh
git -C <fork checkout> fetch origin main
git -C <fork checkout> rev-list --first-parent origin/main | grep -qxF "$(cat <site directory>/distro.commit)"
```

A pin never goes back: promote orders the distro commits, and refuses one older
than the last it promoted (`newer-than-last-promoted`). To undo a distro
change, revert it on the distro's `main` and pin the revert.

`cmd/render --site-dir` itself does not read the pin: it renders with the
checkout it runs in, so that a draft can be rendered with a branch.

## The CUE modules a site pins

A site can take a package, such as the Holos API, as a signed CUE module. It
pins the version, and nothing of the package goes into Git. Three files in the
site's `cue/cue.mod/` say which modules it takes:

| File | What it holds | Who writes it |
| --- | --- | --- |
| `module.cue` | the module file of `holos/`, with the site's `deps` added | `cue mod get` |
| `holos.keys` | the public key that the site trusts for each module path | you, once for each key |
| `holos.sum` | the digest and the content hash of each module | `holos module check` |

A site has all three or none. `cmd/render` refuses any other file below the
site's `cue.mod/`, such as `local-module.cue` or a copy in `pkg/`, since nothing
checks those.

### Pin a module

Do this with the tools of the distro commit that the site pins, which
`holos/tools.sh` installs in `.tools/bin`. This example takes
`packages.holos.run/api`, whose public key is in the file `<public key>`:

```sh
cd <site directory>/cue
mkdir -p cue.mod
cp <fork checkout>/holos/cue.mod/module.cue cue.mod/
echo "packages.holos.run/api $(grep -v -e '---' <public key> | tr -d '\n')" >> cue.mod/holos.keys
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
cue mod get packages.holos.run/api@v0.1.0
holos module check
```

`cue mod get` adds the module that it names and not the modules that one imports.
When the render stops with `cannot find package`, run `cue mod get` for the module
of that package too, and then `holos module check`.

A key's line holds the base64 lines of its PEM file, joined into one. A path that
ends in `/...` covers every module below it, and the longest path wins.

Then import the package in the site's CUE, render, and commit `cue.mod/` with the
rest. Don't run `cue mod tidy` in the site's `cue/`. It holds only a part of the
module, so tidy doesn't see every import.

`module.cue` takes the place of the one in `holos/`. It may differ from that one
only in `deps`, and has each dep that `holos/` has, at the same version.
`cmd/render` refuses it otherwise. So after a distro change of
`holos/cue.mod/module.cue`, make the same change in the site.

### Raise a version

```sh
cd <site directory>/cue
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
holos module outdated
cue mod get packages.holos.run/api@v0.2.0
holos module check
```

Then render again. The pull request shows the new version in `module.cue`, the new
digest and hash in `holos.sum`, and, for a site that commits its render, each
object that changes.

### What a render checks

For a site with pins, `cmd/render` does this before it loads any CUE of the site
(`cmd/render/modules.go`):

1. It gives CUE a new, empty cache in its temporary directory. So it never reads a
   module from the cache of the user.
2. It runs `holos module check`, which gets each module from the registry and
   verifies its signature. An unsigned module, a signature for another version, a
   module whose content is not what `holos.sum` says, and two major versions of
   one package each stop the render.
3. It compares `holos.sum` with what the check writes. A file that is not current
   stops the render, so a new version without its new line never renders.

`cue vet` and the render then get the modules from the same registry, into that
cache. `holos` compares the content of each module that it loads with `holos.sum`
again, so a registry that changes after the check stops the render. A site with no
pins has none of these steps.

A render of such a site needs the registry until it ends: `quay.io`, which sends each download on
to `cdn01.quay.io` to `cdn06.quay.io`. Set `CUE_REGISTRY` to use a mirror instead,
such as one that `cue mod mirror` made. A mirror needs the signatures too, which
are OCI 1.1 referrers. It needs no trust, since the check verifies what it serves.

`promote` needs no module and no registry. It renders nothing, and compares a
render with the one that Git holds.

## A site's own component

A component may be private to a site: its CUE, and the files it vendors,
are in the site directory, and neither its source nor its render is in the
fork. The garage's holos-api is one. The module keeps what its other
components read of it and nothing more:

- **Its registry entry**, unless the site keeps that too ([A component the fork
  does not name](#a-component-the-fork-does-not-name)), marked `siteOnly: true`
  ([`holos/registry.cue`](../holos/registry.cue)), so a cluster names it in
  its `components`, its pin turns it on, and its sync wave holds its place.
  It is alone at its level of the registry, which `cue vet` checks, so the
  wave is its own.
  A render with no site directory renders neither the component nor its
  Application, so the committed render holds no file of it.
- **The provider's shape** the other components read, such as `HolosAPI` in
  [`holos/components/holos-api.cue`](../holos/components/holos-api.cue): its
  namespace, roles, hosts and the flags other components pass for it.

The site holds the component's directory whole, at
`cue/components/<name>/`, laid out as a component in `holos/components/` is,
with its `typemeta.yaml` and anything it vendors. `cmd/render` takes every
regular file of a directory under `cue/components/` that the module does not
have. The site names each such component in a file of package holos, on a
line of its own, as promote reads it:

```cue
site: clusters: ["alpha"]
site: components: ["holos-api"]
```

`cmd/render` refuses a directory the list leaves out and a name with no
directory, and the module refuses a name that is no `siteOnly` entry of its registry. A site
render warns of a cluster of the site that takes a `siteOnly` entry the site
does not list: the platform renders such an entry only where the site lists
it, so the render drops the component and its Application. promote refuses
that render, since its Applications leave the entry's sync wave unused. A
fork that marks a component `siteOnly`, or names a new one on a cluster,
before the site adds it, stops that cluster's promotions there, and the
cluster keeps what it runs until the site catches up. A site that only
shows the way, such as `examples/site`, still renders.

### The site commits the component's render

Nothing in the fork's signed commit says what a site's own component
renders, so the signed site commit must. The site commits the component's
render, as the fork commits its own, at
`deploy/clusters/<cluster>/components/<name>/` of the site directory, laid
out as `holos/deploy/clusters/<cluster>/` is. The garage's site directory
writes it with its `render/render-site`, which checks out the distro commit
the site pins, runs `go run ./cmd/render --site-dir <site> --out <tmp>` in it
and copies
`clusters/<cluster>/components/<name>/` of each component of its own;
`--check` fails when the committed render is not current, and the site's CI
runs it. The render is the fork commit's as much as the site's, so a site
commit that moves `distro.commit` also holds the render made with the new
commit. With a stale one promote refuses the pair and the cluster keeps what it
runs.

The render worker's promote (`cmd/promote/sitecomponents.go`) takes a file
the committed render lacks only where:

- the site commit lists the component in `site: components` and the cluster
  in `site: clusters`, each on a line of its own at the top level of a file,
  outside any block and any string, and holds `cue/components/<name>/` with
  a CUE file in it;
- the fork commit's `holos/registry.cue` marks the name `siteOnly` on an
  entry of its own line, `{name: "<name>", ..., siteOnly: true}`, the only
  entry of that name, and the fork commit holds no
  `holos/components/<name>/`, and its committed render of the cluster no file
  below `components/<name>/` and no `application-<name>.yaml`, so a site
  cannot take a public component's name;
- the files below `components/<name>/` of the components artifact are
  exactly those of the site commit's
  `deploy/clusters/<cluster>/components/<name>/`, byte for byte, none more and
  none fewer, and none is an Application or AppProject;
- its Application, `application-<name>.yaml` beside the root Application's,
  is the committed Applications' own template, the one most of them share
  with no `ignoreDifferences`, with the component's name, directory and sync
  wave in its place, moved to the components artifact as every committed
  Application is. Its wave is the one the registry keeps for it, a wave no
  committed Application holds: the site's components the cluster renders take
  the unused waves in the registry's order, and every wave below the last
  committed one must then be held. A site's component never takes a wave
  after the last committed one, so the signed distro commit decides which
  clusters take it: a `siteOnly` entry is never a cluster's last
  component in the registry.

Every other file is checked against the committed render as before. The
strings of `cue/components/` are code, not the site's values, and give no
value in place of an example.

The tests of a site's own component are the site's too, in a tree of both
([Test a cluster the site owns](#test-a-cluster-the-site-owns)). The garage's
`render/test-site` runs them.

### A component the fork does not name

A `siteOnly` entry tells every reader of the fork the component's name and its
place in the sync order. A site that keeps those to itself adds the entry to
the registry from its own files instead, in a file of package holos, by name:

```cue
site: registry: {
	reports: {priority: "optional", after: "kargo"}
	"reports-ui": {priority: "optional", after: "reports"}
	guide: {priority: "optional", with: "hello"}
}
```

An entry has the fields of any registry entry (`#Registration`,
[`holos/registry.cue`](../holos/registry.cue)), such as `requires`,
`syncOptions` and `ignoreDifferences`, and says its place by another entry, one
of the fork's or one of the site's own:

- `after` puts it at a level of its own, straight after the level of the entry
  it names. Two entries after entries of one level share that new level. On a
  cluster that takes such an entry, the sync wave of each later level is one
  more.
- `with` puts it at the level of the entry it names, beside it, so no other
  component's sync wave changes. The level of a `siteOnly` entry takes no
  other.

The component's directory is `cue/components/<name>/`, as above, or the
entry's `component` names another directory: one of the site's, or one of the
fork's, for one more instance of a component that takes parameters. A cluster
takes an entry up to `standard` always, and an `optional` one where its
`components` name it. That list is one value, so the file that defines the
cluster names the component, in the fork or in the site.

`cue vet` refuses an entry with the name of one of the fork's, with no
priority, with no place or two, or with a place that is no entry, and
`cmd/render` refuses an entry with no directory and a directory with no entry.
The name is not in `site: components`, which is for `siteOnly` entries alone.

promote compares a render with the fork's committed render, which knows
nothing of such an entry, and refuses a cluster that takes one. So use it only
on a cluster that the site owns ([A cluster the site
owns](#a-cluster-the-site-owns)) or that does not deploy through promote, and
a `siteOnly` entry on any other.

### A site's own server of static sites

holos-api serves the [static sites](static-sites.md) of a cluster that pins
`holosAPI.staticSites`. A site directory can bring a program of its own in its
place, and a kind of its own to publish with. The cluster then pins no
`holosAPI.staticSites` and says who the program is
([`holos/clusters.cue`](../holos/clusters.cue)):

```cue
providers: holosAPI: siteServer: {
	namespace:      "pages"
	serviceAccount: "pages"
	service:        "pages-gate"
	actorHosts: ["page-*"]
}
```

The module then makes for that program what it makes for holos-api: the zone
`*.<project>.sites.<domain>` of each project with its listener and its
certificate, the route to `service` in `namespace`, the sign-in host, the
right to edit each project's atespace, a place on the list of Substrate's
router, and the listener of the upload name in `namespace`
([public-names.md](public-names.md)). The shim lets nobody reach an actor whose
name `actorHosts` has. The site directory holds the rest:

- the component that installs the program, with its Keycloak client and a DENY
  rule for `actorHosts` on the shim's Gateway;
- the kind, KRO's leave to make it (`KRO: teamCRDs`), and to write what each of
  its objects becomes (`KRO: teamChildren`, [`holos/components/kro.cue`](../holos/components/kro.cue));
- the entry `static-sites` of `providers.holosAPI.capabilities`, with its
  instructions and its resources, since the Holos API does not know the kind.

## A cluster the site owns

A site can keep a whole cluster to itself: its CUE, its pins and its render
are in the site directory, and the fork holds none of them. The site says so
in a file of package holos, on a line of its own, as promote reads it, beside
its `site: clusters`, which names the cluster too:

```cue
site: clusters: ["alpha"]
site: owns: ["alpha"]
```

The site directory then holds, for the cluster:

- its definition, `clusters: alpha: {...}`, in `cue/`, and that of the site it is
  on, `sites: <name>: {...}`, unless the fork has it;
- its pins, in `cue/pins/alpha.cue`. The fork's `holos/pins/pins.cue` still
  holds their schema;
- its whole render, in `deploy/clusters/alpha/`, as `cmd/render --site-dir`
  writes `clusters/alpha/`, with the site's real values.

promote (`cmd/promote/siteowned.go`) reads the cluster's committed render and
its pins from the site commit in place of the fork's. It refuses a candidate
that changes, adds or lacks a file, and nothing may stand in place of an
example value. The Applications and AppProjects are compared as data, and may
differ only in where they sync from, which is always the cluster's own
registry, at the digest promote checked.

promote compares the candidate with the render that the site commits, so it
does not see an object that is gone from both. Argo CD then deletes that
object from the cluster. Compare the objects of the new render with those of
the site's `main` in a check of each pull request of the site, before the
merge.

A cluster is never in both places. promote refuses a cluster that the site
owns while the fork commit holds a render of it or its
`holos/pins/<cluster>.cue`, and a cluster that neither commit holds. It never
falls back from one to the other. So the fork commit that drops a cluster
comes first, and the cluster keeps what it runs until a site commit owns it.
The rest of promote is the same: both commits are signed by a key the fork
trusts, and each is on its `main` and descends from the last one promoted.

**One signed commit decides.** For any other cluster, two signed commits must
agree on what runs: the fork's, which holds the render, and the site's, which
holds the values. For a cluster that the site owns, the site's commit decides
alone. GitHub signs a merge made in its UI, and a commit an app makes through
its API, with a key the fork trusts, so whoever can write to the site's `main`
controls every cluster the site owns. Before a site owns its first cluster,
list the people, the apps, the tokens and the deploy keys that can write to
its repository, and keep only those that must.

### Test a cluster the site owns

The tests of the platform, `holos/rendertest`, read the committed renders in
the tree they are in: here, those of the example cluster and of every cluster the
fork holds. A site runs the same tests for its own cluster in a check of its own
repository. The check makes a temporary tree from the fork at the pinned commit,
and copies onto it:

- the site's `cue/`, over `holos/`. For a site that pins CUE modules, its
  `cue.mod/module.cue` replaces the fork's, and the tests need `CUE_REGISTRY`
  ([The CUE modules a site pins](#the-cue-modules-a-site-pins));
- the site's `deploy/clusters/<cluster>/`, over
  `holos/deploy/clusters/<cluster>/`, for each cluster that it owns;
- the site's own test files, into `holos/rendertest/`.

It then runs `go test ./holos/rendertest` there. One of the site's test files
sets the variable `site` in an `init` function
(`holos/rendertest/site_cluster_test.go`): the name of the site's cluster, and what
the cluster has beside the foundation. The tests that read one cluster at a time
then read that one too. Set `RENDERTEST_TOOLS`, `ADMISSION_ENVTEST` and
`KRO_CONTROLLER_ENVTEST` to `1`, or the tests that need a tool are skipped.

## What the fork commits

A fork commits its render: `holos/deploy/`, which `holos/render.sh` writes and
CI's Render job checks against the CUE (`.github/workflows/ci.yaml`). A fork
that wrote its site's render there and committed it would publish every value
the site directory keeps. So a public fork keeps its committed render as
`render.sh` makes it, from the public CUE with the example values, and keeps
the site's render, from `cmd/render --site-dir`, out of git.

Its clusters then deploy the site's render as an artifact, outside git, which
is the path the garage takes: the render worker
([`render-worker.md`](render-worker.md), The site) reads the site directory
with a read-only deploy key of the site's repository alone, renders a pair
of a distro commit and a site commit, and pushes the render to the cluster's
registry, which its Argo CD reads once promote has checked it. The site commit
pins the distro commit, and a push to the site's `main` starts a render, while
a push to the distro starts none. promote checks
that the site commit is signed by a key the distro trusts and is on the
site's `main`, and that the render differs from the committed render only
where the committed render holds an example value, by a value the site's
files hold. A site's render is never committed to the fork, and its digests
go only to the private registry and its attestations. Only a cluster that
promotes from artifacts (Promotion, `holos/components/promotion.cue`) takes
this path; the others sync a git repository (`#Source`, `holos/argocd.cue`).

A fork with no render worker, that has to deploy its site's values from git,
keeps the fork private. Such a fork has no need for a site directory: its values
can be in `holos/clusters.cue` and its committed render. But Argo CD reads a cluster's `repoURL` anonymously, and the platform
renders no git credential (`#Source`, `holos/argocd.cue`), so a private fork
needs a repository Secret in Argo CD's namespace, made by hand on each
cluster, with a token that can read the fork.

## How the garage does it

The garage is the site the distro runs at, and it takes the same path, not a
second one. Its site directory is a private repository with the layout above:
the site's values in `cue/`, its node network in `network.json`, and each
cluster's `talosvm.json` and drop-ins under `clusters/`. `talosvm` reads it
for every garage cluster.

The site owns every cluster of the garage: marina, shipyard, treasury and ate1
([A cluster the site owns](#a-cluster-the-site-owns)). Their definitions, pins,
projects, the people of those projects and their whole renders are in the site
directory, and so are the values that they share, `sites.garage`: the private
domain, the owner, the resolver and the Ceph cluster. The distro holds none of
it, and no example in its place. The site directory also holds what the render
worker, which runs on shipyard, reads of the other clusters: its targets
(`renderWorkers`) and their CAs (`ClusterRoots`). The worker renders all four
with the site directory. A push to the site's `main` starts a render of each
cluster whose committed render or pins it changes.

They did not move in one step. First the site's `cue/` set a cluster's own
values, equal to the module's. Then the render worker rendered the cluster with
the site directory, and only then did the values in the module become example
defaults. The values that the clusters share moved after the clusters, in the
same way. Last, each cluster moved whole, and `sites.garage` after the last of
them. Take the same path for a cluster that runs already. A new cluster can
start in the site directory whole.

A committed tree with example values, such as `holos/deploy/clusters/estuary/`,
carries a `README.md` that says its values are examples and that the cluster
deploys from an artifact rendered with its site directory. The argocd-apps
component renders it, from `holos/components/argocd-apps/cluster-readme.md`,
into the tree of each cluster in `RenderWorker.sites` that the site does not
own, so `render.sh` keeps it and promote's committed-render gate finds it in
both the committed tree and the components artifact, where Argo CD, which reads
no markdown, leaves it. The CoreDNS Deployment carries no hash of its Corefile,
which would hold the resolver in a form promote cannot check
(`holos/components/coredns/coredns.cue`).

For a command that reads the files of these clusters, such as `cmd/render`, give
the site directory with `--site-dir`. The site's own tests of them are there too
([Test a cluster the site owns](#test-a-cluster-the-site-owns)).
