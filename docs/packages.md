# Packages: a component as a signed module

A package is a component that is not in the distro. It is a signed CUE module below
`packages.holos.run`, such as the Holos API, `packages.holos.run/api`. You pin a
version, and your render gets the module from its registry. The package names its own
image, so your cluster needs no registry of its own.

The packages have a commercial license, `LicenseRef-Holos-Commercial`. Each one has
its text in the file `LICENSE`. The distro itself uses none of them, and its Apache
License does not cover them.

To install all of them, or to upgrade one, follow [Install and upgrade the Holos
packages](install-packages.md). This page has the details.

## Where the files go

You add the same four kinds of file in both cases:

| You have | Put the files in | Render with |
| --- | --- | --- |
| a fork alone | `holos/` of the fork | `holos/render.sh` |
| a fork and a [site directory](sites.md) | `cue/` of the site directory | `cmd/render --site-dir` |

Use one place and not both. With a site directory, everything of a package is there,
and the fork stays as it is.

| File | What it holds |
| --- | --- |
| `cue.mod/module.cue`, `cue.mod/holos.keys`, `cue.mod/holos.sum` | the version, the key that you trust, and the hashes of what was verified ([The CUE modules a site pins](sites.md#the-cue-modules-a-site-pins)) |
| `components/<name>/` | the call of the package |
| a file with `site: components` | the names of the components that you added |
| the cluster and its pins | `<name>` in the cluster's `components`, and what turns it on |

## Add the Holos API to a fork

[`examples/holos-api/`](../examples/holos-api/) has the files of the first three rows.
You need a cluster with the ingress Gateway and Keycloak, which every cluster of the
distro has. It needs no Quay.

1. Copy the files, from the root of your fork:

   ```sh
   cp -R examples/holos-api/holos/. holos/
   ```

   The copy replaces `holos/cue.mod/module.cue`. If your fork pins other modules
   already, copy the other files only, and add this one to your own as
   [Pin a module](sites.md#pin-a-module) says.

2. In the entry of your cluster in `holos/clusters.cue`, add `"holos-api"` to the list
   `components`.

3. In `holos/pins/<cluster>.cue`, turn it on:

   ```cue
   holosAPI: {enabled: true, impersonation: true}
   ```

   With `impersonation`, the server writes a record as the person who asked, through
   holos-authenticator. Without it, the server writes as itself.

4. Verify the signature of the module, and render:

   ```sh
   holos/tools.sh
   export PATH="$(holos/tools.sh bin):$PATH"
   (cd holos && CUE_REGISTRY=packages.holos.run=quay.io/holos-run holos module check)
   holos/render.sh
   ```

   The check must print `verified packages.holos.run/api@v0`. It also renders the
   platform, into a temporary directory, to see that no two components make one
   object.

5. Commit the files and the render, and push. Argo CD then syncs the Application
   `holos-api`. The API answers at `https://holos-api.<ingress domain>`.

To see that it works:

```sh
curl -sS https://holos-api.<ingress domain>/healthz
```

## What you write, and what the distro knows

The distro has one struct, `Packages` ([`holos/components/packages.cue`](../holos/components/packages.cue)),
with what it knows of the cluster for each package: the names of the hosts, the
Gateway, the issuer of the tokens, the groups, the user of Argo CD and the bundle of
CAs. So a call is short:

```cue
if HolosAPI.enabled {
	_api: api.#Component & {config: Packages.api}
	holos: spec: tasks: _api.taskSet.spec.tasks
}
```

Add only what the distro cannot know. A name that the package does not have stops the
render with `field not allowed`, and so does a value of the wrong form.

| `Packages` field | Package | What you add |
| --- | --- | --- |
| `api` | `packages.holos.run/api` | nothing |
| `actors` | `packages.holos.run/actors` | `imagePrefixes`, the images that it may run |
| `"static-sites"` | `packages.holos.run/static-sites` | `actors`, which is `platform` of the package `actors` |
| `broker` | `packages.holos.run/broker` | nothing |
| `artifacts` | `packages.holos.run/artifacts` | nothing |

`actors` and `"static-sites"` are there on a cluster with [static sites](static-sites.md),
and `broker` on one that names `holos-broker`.

## Add the broker

The [platform broker](platform-broker.md) makes the projects that people claim in the
Holos console. Its component has the name `holos-broker`, as its entry in
`holos/registry.cue` has. A cluster can run it without the Holos API:

```cue
package holos

import "packages.holos.run/broker"

if Takes["holos-broker"] {
	_broker: broker.#Component & {config: Packages.broker}
	holos: spec: tasks: {
		_broker.taskSet.spec.tasks
		// The distro reads from the cluster's pin what the broker can do.
		if "v\(Cluster.pins.holosBroker.version)" != _broker.platform.version {
			pin: "pins.holosBroker" & "set it to \(_broker.platform.version)"
		}
	}
}
```

The check compares the version alone, so take the digest from the notes of the same version.

Put this in `components/holos-broker/holos-broker.cue`, copy `typemeta.cue` and
`typemeta.yaml` of [`examples/holos-api/`](../examples/holos-api/) beside it, and add
`"holos-broker"` to `site: components`, such as in a file `packages.cue`:

```cue
package holos

site: components: ["holos-broker"]
```

Then trust the keys and pin the module. The second command adds the lines that your file does not
have yet. In a fork, from its root:

```sh
touch holos/cue.mod/holos.keys
grep -vxFf holos/cue.mod/holos.keys examples/artifacts/holos/cue.mod/holos.keys >> holos/cue.mod/holos.keys
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
(cd holos && cue mod get packages.holos.run/broker@v0.6.0 && holos module check)
```

[Set the site's values](platform-broker.md#3-set-the-sites-values) has the values of the
cluster.

A site directory has to [own the cluster](sites.md#a-cluster-the-site-owns), or the cluster
must not deploy through promote, which refuses the Application's rule for the Secret.

Argo CD must leave the Secret of the enrollment token alone, or a sync empties it. The
distro sets that on the Application `holos-broker`. When you install the package without
the distro, set it from `argoCD` of `broker.#Component`.

### On a cluster with no volume, or on GKE

The broker keeps its identity on a volume, and a CiliumNetworkPolicy holds it to the hosts
that it may reach. Two values of its `config` change that, each on its own:

```cue
state: "Secret"
egress: {
	policy: "FQDNNetworkPolicy"
	apiServer: ["192.0.2.2/32"]
}
```

- **`state: "Secret"`** keeps the identity in the Secret `holos-broker-state`, so the broker
  can move to any node. Whoever can read this Secret can connect as the broker, so give
  nobody more rights on it than on the enrollment token. `kubectl drain` needs
  `--delete-emptydir-data`, and up to an hour of usage counts is lost when the pod stops.
  The condition `StateKept` of the broker says how the Secret stands.
- **`egress: policy: "FQDNNetworkPolicy"`** is for GKE with Dataplane V2, on a cluster made
  with `--enable-fqdn-network-policy`. `apiServer` has the addresses of the API server.
  `kubectl get endpointslices kubernetes` shows them. They change when you make the cluster
  again, and with a wrong one the broker cannot start.

Choose `state` before you enroll the broker. The identity does not move from one to the
other: a later change needs the StatefulSet deleted first, and then a new token from the
console.

Do not add an ignored difference for `holos-broker-state` to the Application. With
`RespectIgnoreDifferences=true` Argo CD then writes the data that it read, which can be an
older identity.

## Take several packages at once

The metapackage `packages.holos.run/artifacts` installs nothing of its own. It takes the
values that the packages share once, connects the packages, and names the versions that
were tested together. So a cluster with static sites needs one call, in a file that all
components see, such as `components/artifacts.cue`:

```cue
package holos

import "packages.holos.run/artifacts"

_Artifacts: {
	if HolosAPI.enabled {
		artifacts.#MetaPackage & {config: Packages.artifacts}
	}
}
```

Each component then takes its own TaskSet, such as `actors` in
`components/actors/actors.cue`:

```cue
if Takes.actors {
	holos: spec: tasks: _Artifacts.taskSets.actors.spec.tasks
}
```

The TaskSets are `api`, `actors`, `"static-sites"` and `broker`, and their components have
the names `holos-api`, `actors`, `static-sites` and `holos-broker`. On a cluster without
static sites, `actors` and `"static-sites"` are off. The broker is off on each cluster that
does not name `holos-broker`. A cluster with a broker needs `artifacts` v0.6.0
or later, or `broker` v0.4.0 or later when the broker comes alone, since the distro's rules name
the broker's namespace, `holos-system`. Without the Holos API there is no call of
`artifacts`, so there the broker comes alone.

A package can also come alone, as above, with the same values. Pin the modules that
`artifacts` names too, since `holos.sum` needs a line for each. When something else in
your site needs a newer version of one, `holos module check` warns that `artifacts` did
not test it, and the render goes on.

The distro reads which packages are on from the name `_Artifacts`, so keep that name.

## On a laptop

`tidepool`, the laptop cluster of the [getting-started guide](getting-started.md), has no
room for the packages. `tidepool-large` has. It is the same cluster on a larger control
plane and worker, and it has the parts of the platform that the packages need: KRO, the
kind `ProjectRoot` for the projects that people claim in the Holos console, and claims'
atespaces made from Atespace records alone.

It installs no package. In your fork, add the files above, and put what turns them on in
the cluster `tidepool-large` and in `holos/pins/tidepool-large.cue`. Then:

```sh
./tidepool.sh up -cluster tidepool-large
```

It renders with your packages, stops for a commit and a push as tidepool does, and goes on
when you run it again.

| The machine | tidepool | tidepool-large |
| --- | --- | --- |
| Memory | 16 GB | 24 GB |
| CPUs | 6 | 6 |
| Memory limit of the control plane | 3.5 GiB | 5 GiB |
| Memory limit of the worker | 7 GiB | 9 GiB |

The two nodes may use 14 GiB, so a machine with 16 GB has little left for a desktop. We
measured the cluster on 2026-12-29 in a Debian 13 VM, with the API, the static sites, the
broker without its token, and one site that a person had just opened. The control plane
used 3.4 GiB and the worker 6.2 GiB, page cache that the kernel can take back not counted.
The cluster's volumes held 12 GB. The first `up` took 42 minutes on a spinning disk. Your
own workloads come on top of this.

- The two clusters use the same ports of your machine, so run one at a time.
- Your fork's first claim, `sample`, is on both.
- Leave `holos-broker` out until you register the cluster in the Holos console, with the
  ID `tidepool-large`. The render refuses the broker without `delegatedWrites`, which
  needs the audience that the console gives you. Set the two together
  ([The platform broker](platform-broker.md)). The broker then waits for its token.
- The static sites run in one gVisor worker of 1 GiB. It has room for five sites awake at
  once, or for three while the two demo actors that `up` makes are awake too.

## Turn one package off

A cluster with static sites can run without the package `static-sites`, for example. Set
one field in the call:

```cue
_Artifacts: {
	if HolosAPI.enabled {
		artifacts.#MetaPackage & {config: Packages.artifacts & {
			packages: "static-sites": enabled: false
		}}
	}
}
```

The call is for every cluster of the site. To turn the package off on one cluster, put
the field in `if Cluster.name == "<cluster>" {...}`.

The render then leaves out the component, its Application, and the Capability of the
same name. You can leave the names in `components` and in `capabilities` of the cluster,
so to turn the package on again you remove the field. No other Application changes.
KRO's right to make the kind goes too, when `if Takes["static-sites"]` gives it
([Turn them on](static-sites.md#turn-them-on)).

- **`static-sites`** can go alone. `actors` stays, and still admits the image of the
  static sites. Set `packages: actors: config: imagePrefixes` for other images.
- **`actors`** can go only with `static-sites`. Else the render stops, and says that
  `static-sites` needs `actors`. When both go, take `siteServer` and the capability
  out of the cluster too, or the distro keeps the routes to a program that is not there.
- **`holos-broker`** goes when you take its name out of the cluster's `components`. Read
  [Uninstall](platform-broker.md#uninstall) first.
- **`api`** has no such field, since `actors` and `static-sites` need it. The pin of the cluster,
  `holosAPI: enabled`, turns it off.

Before you turn a package off on a cluster that runs it, decide what becomes of the
objects that exist, such as the sites that people published. We tested the render, and
not what happens to them on a live cluster. For static sites, read
[Turn them off](static-sites.md#turn-them-off) first.

## Use a copy of the image

Each package takes the name of a repository of your own, for a cluster that cannot
reach `ghcr.io` or must not. Copy the image by its digest, and name the repository
in the component's directory:

```cue
_api: config: image: {
	repository: "registry.example.com/holos-api"
	pullSecret: "registry-example"
}
```

The tag and the digest still come from the package, so the copy must be the same
image. Leave `pullSecret` out for a repository that needs no login. The Secret is
yours to make, in the namespace of the component. The distro makes no repository and
no Secret for it, in the cluster's own Quay either.

An emergency update of the broker names its image at `ghcr.io`. When the nodes cannot
pull from there, set `broker: emergencyUpdate: false` in the cluster's entry too.

A copy of the modules is a value of `CUE_REGISTRY`
([What a render checks](sites.md#what-a-render-checks)).

## Raise a version

```sh
cd holos
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
holos module outdated
cue mod get packages.holos.run/api@<version>
holos module check
./render.sh
```

The check writes the new line of `holos.sum`. Read the diff of the render, and the
file `CHANGELOG.md` of the package, and commit both files of `cue.mod/` with the
render. A render refuses a module whose version or content is not in `holos.sum`.

## Remove it

Take the component out of the cluster's `components` and its pin, render and push.
Argo CD deletes what the package made, but for the definitions of its kinds. Those
stay, since every object of a kind goes with its definition.
