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
  cue/                         CUE files of package holos, which cmd/render adds to holos/
    site.cue                   site: clusters: [...], and the site's values
    <cluster>.cue              a cluster's own values
    pins/<cluster>.cue         the pins of a cluster the module does not have
  network.json                 the site's node network, which talosvm reads
  clusters/<cluster>/
    talosvm.json               the cluster's talosvm config
    systemd/...                drop-ins, such as etcd-snapshot@<cluster>.service.d
```

- **`cue/`** holds CUE files laid out as the module in `holos/` is: files of
  package holos at its root, and a file of package pins at
  `cue/pins/<cluster>.cue`. `cmd/render` takes every `*.cue` file under
  `cue/`, at any depth, and leaves out any other file, such as a
  `cue/README.md`. A site's file adds to the module and never replaces one of
  its files: a path the module already has is refused, and so is anything
  under `deploy/` or `cue.mod/` (`cmd/render/main.go`, A site directory).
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
example values, which sets marina's: copy it out of the clone and put your
site's values in place of its examples. Its README says how to render and
build with it, and the rendertest `TestExampleSite` renders it on every pull
request, so it stays in step with the public CUE.

## Adding a site and its clusters

1. **Add the site and its clusters to the public CUE**, in
   `holos/clusters.cue`, as [Clusters](../holos/README.md#clusters) and
   [Adding a
   cluster](../holos/README.md#adding-a-cluster) say, with every value the
   site sets written as a default that is an example value: an address in
   RFC 5737's documentation networks, `192.0.2.0/24`, `198.51.100.0/24` and
   `203.0.113.0/24`, and a name under `example.com`, `example.net`,
   `example.org` or the TLDs `.example` and `.test` (RFC 2606). A default is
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
   `holos/` but `deploy/`, to a temporary directory, adds the site's CUE
   files there, and renders only the site's clusters, into
   `<render directory>/clusters/<cluster>/`. It writes nothing into the
   checkout. `--out` may be absent or empty; it is refused when it is in the
   checkout, holds the checkout or a link, or is not empty and not a
   previous render.

   After the render it fails when a file of a site's cluster still holds an
   example value, an RFC 5737 or RFC 3849 address or an RFC 2606 name, and
   names the file and the line: a value the site left out renders as the
   example. It cannot find a default that is not an example value, such as
   the `fsid` above, so check those by hand. It does not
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
registry, which its Argo CD reads once promote has checked it. A push to the
site's `main` starts a render, as a push to the distro does. promote checks
that the site commit is signed by a key the distro trusts and is on the
site's `main`, and that the render differs from the committed render only
where the committed render holds an example value, by a value the site's
files hold. A site's render is never committed, and its digests go only to
the private registry and its attestations. Only a cluster that promotes from
artifacts (Promotion, `holos/components/promotion.cue`) takes this path; the
others sync a git repository (`#Source`, `holos/argocd.cue`).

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
for every garage cluster. Its clusters' CUE values move out of
`holos/clusters.cue` to the site directory one cluster at a time, each with
example defaults left in their place. marina's have moved: its own addresses
are example defaults in `holos/clusters.cue`, each marked `// example`, and
in its committed tree, and the site's `cue/` sets them. Its committed tree,
`holos/deploy/clusters/marina/`, carries a `README.md` that says its values
are examples and that the cluster deploys from an artifact rendered with its
site directory: the argocd-apps component renders it, from
`holos/components/argocd-apps/cluster-readme.md`, into the tree of each
cluster in `RenderWorker.sites`, so `render.sh` keeps it and promote's
committed-render gate finds it in both the committed tree and the
components artifact, where Argo CD, which reads no markdown, leaves it. The other clusters' values, and the site's
shared values, are still in `holos/clusters.cue`. The render worker on
shipyard renders marina with the site directory (`RenderWorker.sites`,
`holos/components/render-worker.cue`), and a push to the site's `main` starts
a render of marina.
