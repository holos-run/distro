# An example site directory

A complete site directory, laid out as a real site's is, for a fork to copy
and fill in. A site directory holds a site's real network values, which a
public fork does not commit: `cmd/render --site-dir` and `talosvm -site-dir`
read it from outside the checkout. [A site of your own](../../docs/sites.md)
is the how-to; this directory is what it describes.

Every value here is an example: addresses in RFC 5737's documentation
networks and names RFC 2606 reserves, as the public CUE's defaults are. None
is anyone's network.

```
site/
  README.md                    this file, which cmd/render leaves out
  cue/                         CUE files, and what they embed, which cmd/render adds to holos/
    site.cue                   site: clusters: ["marina"], the clusters this site sets,
                               and the site's shared values (sites.garage)
    marina.cue                 marina's own values
  network.json                 the site's node network, which talosvm reads
  clusters/marina/
    talosvm.json               marina's talosvm config
```

It sets `marina`, the distro's cluster whose values moved out of
`holos/clusters.cue` into the garage's site directory: its ingress
LoadBalancer block and its API server's address are example defaults there,
each marked `// example`, and `cue/marina.cue` sets them. The garage
site's shared values, its resolver and its Ceph cluster's fsid and monitors,
are example defaults there too, and `cue/site.cue` sets them. So it renders
against the public CUE as it is, with no cluster of its own. A site of your
own adds its site and clusters to `holos/clusters.cue` with example defaults,
names them in `site: clusters` and sets their values in its `cue/`, as
[Adding a site and its clusters](../../docs/sites.md#adding-a-site-and-its-clusters)
says.

## Copy it out of the clone

`cmd/render` refuses a site directory inside the git checkout, so that a
site's values are never committed by mistake. Copy this directory outside the
clone, and keep the copy in a private repository of its own:

```sh
cp -R examples/site ../my-site
```

## Render with it

From the root of the clone, into a directory outside it:

```sh
go run ./cmd/render --site-dir ../my-site --out ../my-site-render
```

As it is, the render fails after it is written, and names each file and line
that holds an example value: every value this directory sets is one. That is
the check that a site's own render holds none of the public examples
(`cmd/render/main.go`, A site directory). Put your site's values in place of
the examples, in `cue/`, and the render passes. The rendertest
`TestExampleSite` (`cmd/render/example_site_test.go`) renders this directory
on every pull request, and checks that the render fails at that check alone,
on this directory's own values and none of the module's defaults, so the
example stays in step with the public CUE.

## Build with it

`talosvm` reads `network.json` and `clusters/<cluster>/talosvm.json` from the
site directory:

```sh
HOLOS_SITE_DIR=../my-site go run ./providers/talos/cmd/talosvm create -cluster marina -dry-run
```

Their keys are in [Config](../../providers/talos/README.md#config) and [The
site's node network](../../providers/talos/README.md#the-sites-node-network).
`TestCommittedClusters` (`providers/talos/cmd/talosvm`) checks this
directory's `talosvm.json` against its `network.json`, and
`HOLOS_SITE_DIR=../my-site go test ./providers/talos/...` checks your copy
the same way.
