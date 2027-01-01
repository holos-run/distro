# Install and upgrade the Holos packages

This guide is for a platform engineer who has a cluster with the Holos distro, or who makes
one on a laptop. It installs the four Holos packages from their public registry, checks
their signatures, and upgrades them. The registry needs no login. Only the broker needs
something from us: an account in the Holos console, to which we invite you (step 7).

Its address is <https://holos.run/packages/>. The examples use the laptop cluster
`tidepool-large`. Where you use another cluster, put its name in place of that one.

## 1. What you install

| Package | What it installs | What it needs first |
| --- | --- | --- |
| `packages.holos.run/api` | the Holos API, with which people and their agents use what the cluster offers | the ingress Gateway and Keycloak, which every cluster of the distro has |
| `packages.holos.run/actors` | the program that signs people in to a static site, and starts and stops it | the Holos API, and Agent Substrate (`substrate` and `substrate-shim`) |
| `packages.holos.run/static-sites` | the kind `StaticSite`: a project publishes a zip file of pages, and people sign in to open them | `actors`, and KRO (`kro`) |
| `packages.holos.run/broker` | the platform broker, which makes the projects that people claim in the Holos console | KRO, `console-project-root`, delegated writes, and a cluster registered in the console |
| `packages.holos.run/artifacts` | nothing of its own: it configures the four above once, and names the versions that were tested together | |

Each package is a CUE module. You pin its version in Git, your render writes plain
manifests from it, and Argo CD syncs those. The images are public too.

**The license.** The packages are commercial software and not open source. Anyone can pull
them. Your use of them is governed by your agreement with Holos Distributes, Inc., and
without an agreement you have no right to use them. The file `LICENSE` of each package says
so. The distro itself has the Apache License 2.0.

### What is free

| What | What it takes |
| --- | --- |
| The open source components: the distro and the [Holos foundation](https://github.com/holos-run/foundation) | nothing. One release channel, the regular one. Security fixes come in the latest version, the only one supported |
| Static sites, with the Holos API and the broker that it needs | an account in the Holos console |
| Every other capability | a subscription |
| The Capability Studio, to design, sign and deliver capabilities of your own. It is planned, and not available yet | a subscription |
| A stable release channel, with security fixes for older versions. It is planned too | a subscription |

### Before you start

- **A fork of the distro, on its branch `main`.** The releases before v0.6.0 are older than the
  packages. To fork and clone it, follow
  [Fork and clone](getting-started.md#fork-and-clone). Work in the root of that clone.
- **A cluster.** `tidepool-large` has all that the packages need. It takes a Linux machine
  with 24 GB of memory and 6 CPUs, prepared as [What it takes](getting-started.md#what-it-takes)
  says. The 24 GB is our judgment from a test in a VM with 16 GiB and no desktop. You make
  the cluster in step 6. `tidepool` has no room for the packages, and the two use the same
  ports, so take `tidepool` down first.
- **On another cluster,** look that its `components` in `holos/clusters.cue` have the names
  in the table above. The pages of the packages have the versions and the settings that they
  need: [static sites](static-sites.md#what-the-cluster-needs-first), and
  [the broker](platform-broker.md#1-check-what-the-cluster-needs), which also needs
  Kubernetes 1.36 or one more setting.
- **A [site directory](sites.md),** if you have one: put the files of step 5 in its `cue/`
  and not in `holos/`, and render with `cmd/render --site-dir`.

## 2. Tell CUE where the packages are

Install the tools of the render, and set these in each shell that you use for this guide.
Run them in the root of your clone:

```sh
holos/tools.sh
export PATH="$(holos/tools.sh bin):$PATH"
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
export CUE_CACHE_DIR="$PWD/.tools/cue"
```

`CUE_REGISTRY` says that each module below `packages.holos.run` is in `quay.io/holos-run`.
You need no login. `CUE_CACHE_DIR` keeps the modules in your clone, in a directory that Git
ignores. This guide reads files from there.

`holos/render.sh`, `holos/vet.sh` and `tidepool.sh up` set `CUE_REGISTRY` themselves. A
`cue` or `holos` command that you run yourself needs it. **Without it, the error blames
something else.** This one names a module of Argo CD that is not the cause:

```text
go.holos.run/distro/holos@v0: import failed: cannot find package "argoproj.io/application/v1alpha1": cannot expand module graph: module packages.holos.run/actors@v0.1.0 not found:
    ./resources.cue:17:2
```

And `holos module check` says for each package:

```text
problem: packages.holos.run/api@v0.1.1: could not get it from registry.cue.works/packages.holos.run/api: 404 Not Found: name unknown: ...
```

Set `CUE_REGISTRY` and run the command again.

## 3. Check the signatures

`holos module check` checks the signature of each module, against the public key in
`holos/cue.mod/holos.keys` (step 6). It writes the hash of each to `holos.sum`, and the
render refuses a module with another content. In this step you check that this key is ours,
and check a package and its image by hand. You need [cosign](https://github.com/sigstore/cosign/releases) 3.1.7
or later. An older one stops with `unknown flag: --rekor-threshold`.

Get the key. Its SHA-256 is on <https://holos.run/security/#commercial-images>. Git shows
the file as new, so delete it after this step:

```sh
curl -fsSLO https://holos.run/keys/holos-commercial.pub
sha256sum holos-commercial.pub
```

```text
201d9e096aeba83069ea3d08fd416d1bf17573914894a418b3d9a8fb841489be  holos-commercial.pub
```

The file that step 5 gives you has the same key, in one line. This prints that line, and
prints nothing when the two keys differ:

```sh
grep -F "$(grep -v -e '---' holos-commercial.pub | tr -d '\n')" examples/artifacts/holos/cue.mod/holos.keys
```

**A module.** Always give its path and its version, since the signature holds both:

```sh
cosign verify --key holos-commercial.pub --rekor-threshold=0 \
  -a module=packages.holos.run/artifacts@v0 -a version=v0.11.0 \
  quay.io/holos-run/packages.holos.run/artifacts:v0.11.0
```

**An image,** by its digest. The file `CHANGELOG.md` of each package names its image and the
digest ([Read the notes](#read-the-notes)). This one is of the Holos API:

```sh
cosign verify --key holos-commercial.pub --rekor-threshold=0 \
  ghcr.io/holos-run/holos-api@sha256:d21fa16a25526e00724db22ae03d72041791bfaadd06e4dad61c2ce995f4004d
```

Both print `The signatures were verified against the specified public key`. A wrong key,
version or digest prints an error.

`--rekor-threshold=0` says that the signature is in no public log. We keep none for the
commercial packages, and cosign warns of it each time.

**The broker's image has another signature.** Its release workflow signs it, with no key of
ours, and that signature is in the public log. The version is in the identity:

```sh
cosign verify \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity https://github.com/holos-run/agent/.github/workflows/release.yaml@refs/tags/v0.42.0 \
  ghcr.io/holos-run/holos-broker@sha256:6a56e585be2d03caa890939773621577776f1712c75494a97a04c949a741e211
```

## 4. Choose all the packages, or one

- **All of them.** Go on with step 5. You configure `artifacts` once. The broker stays off
  until step 7.
- **The Holos API alone.** Follow
  [Add the Holos API to a fork](packages.md#add-the-holos-api-to-a-fork), whose files are in
  [`examples/holos-api/`](../examples/holos-api/). It has its own commands to check, render
  and see that it works. Come back for [the laptop cluster](#on-the-laptop-cluster) and for
  step 8.
- **The broker alone.** Follow [Add the broker](packages.md#add-the-broker), and then step 7.

## 5. Add the files

All files are in [`examples/artifacts/holos/`](../examples/artifacts/holos/). Copy them over
`holos/` of your fork:

```sh
cp -R examples/artifacts/holos/. holos/
```

| File in `holos/` | What it is |
| --- | --- |
| [`packages.cue`](../examples/artifacts/holos/packages.cue) | the components that your fork adds, and what `tidepool-large` offers |
| [`components/artifacts.cue`](../examples/artifacts/holos/components/artifacts.cue) | the one call of the packages, `_Artifacts` |
| `components/holos-api/`, `actors/`, `static-sites/`, `holos-broker/` | one component for each package, which takes its part of the call |
| [`cue.mod/module.cue`](../examples/artifacts/holos/cue.mod/module.cue) | the versions |
| [`cue.mod/holos.keys`](../examples/artifacts/holos/cue.mod/holos.keys) | the public keys that the site trusts, one in each line: that of step 3, and that of the Holos foundation, which signs `packages.holos.run/shape`, the shared interface of the packages |
| [`cue.mod/holos.sum`](../examples/artifacts/holos/cue.mod/holos.sum) | the digest and the content hash of each module |

The copy replaces `holos/cue.mod/module.cue`. If your fork pins other modules already, keep
your three files of `cue.mod/`, add the two lines of `holos.keys`, and run
`cue mod get packages.holos.run/artifacts@v0.11.0` in `holos/`.

For another cluster than `tidepool-large`, change its name and its ingress domain in
`packages.cue`.

Then change two files by hand.

**`holos/clusters.cue`.** Find `clusters: "tidepool-large": {` and add three names to the end
of its `components`:

```cue
	components: [
		"outside-hosts",
		"substrate",
		"substrate-shim",
		// The kind StaticSite is made by KRO, and so is the project that a person
		// claims in the Holos console.
		"kro",
		"console-project-root",
		"holos-api",
		"actors",
		"static-sites",
	]
```

**`holos/pins/tidepool-large.cue`.** Below `pins: "tidepool-large": {` add:

```cue
	holosAPI: {enabled: true, impersonation: true}
```

You type no gateway, issuer or group: the distro gives the packages what it knows of the
cluster ([What you write, and what the distro knows](packages.md#what-you-write-and-what-the-distro-knows)).
A value that only you know goes in the call, in `components/artifacts.cue`. A name that a
package does not have stops the render. The error has the file and the line of your call:

```text
_Artifacts._components.api._args: error in call to list.Concat: invalid interpolation: field not allowed:
    .../packages.holos.run/api@v0.1.1/api.cue:96:9
    .../holos/components/artifacts.cue:11:82
```

The check prints more errors that follow from this one. Look for the one that starts with
`_Artifacts`, and in it for the last place that is in your own `holos/`.

## 6. Render, commit and sync

Check the modules, and render:

```sh
(cd holos && holos module check)
holos/render.sh
```

The check prints a line that starts with `verified` for each of the six modules, and then
renders into a temporary directory. When it stops, nothing was written.

Look at what the packages add, and commit the files together with the render:

```sh
git status --short
git add holos
git commit -m "Add the Holos packages"
git push origin HEAD
```

### On the laptop cluster

Make the cluster, or bring it up to date. The first `up` writes `holos/fork.cue`, renders,
stops, and prints three `git` commands. Run them, and then run `up` again:

```sh
holos/tools.sh talosctl
./tidepool.sh up -cluster tidepool-large
```

The second `up` waits until every Application is `Synced` and `Healthy`. The first time took
us 40 to 42 minutes on a slow disk. It ends with three `export` lines, the step that makes your
machine trust the cluster, and the command that prints the password of the user `admin`. Do
all three: the commands below need them. [One command](getting-started.md#one-command) says
more.

### On any cluster

Argo CD syncs the commit. Wait until these three are `Synced` and `Healthy`:

```sh
kubectl -n argocd get applications.argoproj.io holos-api actors static-sites
```

### When a sync does not end

Argo CD makes a new Application only when the ones before it are `Healthy`. This names the
ones that are not:

```sh
kubectl -n argocd get applications.argoproj.io | grep -v 'Synced *Healthy'
```

**A render slows down a laptop cluster on the same machine.** It uses all CPUs. In our test
with 6 CPUs, the check and the render took 6 minutes in place of 2, and 22 containers
restarted. All but one recovered by themselves in a few minutes.

**In an older fork, the router of Substrate does not always recover.** The laptop clusters
have the fix since 2026-12-29. In a fork from before that, when `substrate` stays
`Progressing`, look at its pod:

```sh
kubectl -n ate-system get pods -l app=atenet-router
```

When it stays at `1/2` with a restart, it has
[a fault of Substrate](https://github.com/agent-substrate/substrate/issues/3601): one of its
two containers restarted, and the other waits for an end that does not come. Static sites
answer 502 until you restart both:

```sh
kubectl -n ate-system rollout restart deployment/atenet-router
```

To get the fix, take the distro's newest `main` into your fork.

### See that it works

```sh
curl -fsS https://holos-api.tidepool-large.localhost/healthz
kubectl -n holos-api get capabilities
```

The first answers with no error. In the second, `static-sites` has `READY` `True`.

Then publish a page in the project `sample`, which every laptop cluster has. Run this in an
empty directory outside your clone:

```sh
printf '<h1>It works</h1>\n' > index.html
python3 -m zipfile -c site.zip index.html
kubectl apply -f - <<END
apiVersion: sites.holos.run/v1alpha1
kind: StaticSite
metadata: {name: install-check, namespace: sample}
spec: {digest: "sha256:$(sha256sum site.zip | cut -d' ' -f1)"}
END
```

Wait until the site waits for its file, and send it:

```sh
kubectl -n sample wait staticsite/install-check --for=jsonpath='{.status.phase}'=Waiting --timeout=2m
curl -sS --fail-with-body --data-binary @site.zip -H 'Content-Type: application/zip' \
  https://upload.tidepool-large.localhost/upload/sample/install-check
```

Open <https://install-check.sample.sites.tidepool-large.localhost/> and sign in as `admin`.
You see the page. Delete it when you are done:

```sh
kubectl -n sample delete staticsite install-check
```

People and their agents publish through the Holos API and not with `kubectl`.
[Check that they work](static-sites.md#check-that-they-work) has the steps.

**To share a site** with a person who has no role in its project, ask your agent to share it
with their email address. On a cluster with the broker, the project's page in the console has
the form **Share a site** too. The person needs
[a sign-in on the cluster](getting-started.md#4-give-the-product-engineer-a-sign-in-on-the-cluster)
with that address. Nobody tells them, so send them the site's address.

## 7. Connect the cluster with the broker

You need an account in the Holos console, <https://console.holos.build>, and there the role
Cluster Admin or Owner in an organization. You cannot sign up by yourself yet: we invite the
first person of an organization, who invites the others. Ask your contact at Holos
Distributes, Inc. Without an account, leave this step out: the other packages work without
the broker.

[The platform broker](platform-broker.md) describes the broker whole: what it may do, what it
sends to the console, how to release a project and how to uninstall it. Read
[What is not defended](platform-broker.md#what-is-not-defended) and
[What the broker sends to the console](platform-broker.md#what-the-broker-sends-to-the-console)
before you install it.

1. **Register the cluster.** In the console, open **Clusters** and choose **Register a
   cluster**. Its ID is the name of the cluster in `holos/clusters.cue`, here
   `tidepool-large`. The render refuses another one.

2. **Copy two values** from the page of the new cluster: **Delegated writes: issuer** and
   **Delegated writes: client ID**.

3. **Write `holos/packages-broker.cue`.** `issuer` and `audience` are the two values.
   `allowedDomains` has the domains of the email addresses of people who may claim a project
   on the cluster. With none, nobody may:

   ```cue
   package holos

   clusters: "tidepool-large": {
   	delegatedWrites: {
   		enabled:  true
   		issuer:   "https://console.holos.build"
   		audience: "organizations/example-bank/clusters/tidepool-large"
   	}
   	broker: claimPolicy: {
   		allowedDomains: ["example.com"]
   		maxProjectsPerPerson: 3
   		maxProjects:          10
   	}
   }
   ```

4. **Name the component and pin the version.** Add `"holos-broker"` to the end of the
   `components` of the cluster in `holos/clusters.cue`. In `holos/pins/tidepool-large.cue`,
   below `pins: "tidepool-large": {`, add the version and the digest that the notes of the
   package name:

   ```cue
   	holosBroker: {
   		version: "0.42.0"
   		digest:  "sha256:6a56e585be2d03caa890939773621577776f1712c75494a97a04c949a741e211"
   	}
   ```

5. **Render, commit and push** as in step 6. Then wait for the Application, and for the
   others, which delegated writes also change:

   ```sh
   kubectl -n argocd get applications.argoproj.io
   ```

   `holos-broker` comes last, when all others are `Healthy`. That took us 3 minutes. When it
   does not come, see [When a sync does not end](#when-a-sync-does-not-end). Then
   `holos-broker` is `Synced` and `Healthy`, and the broker waits for its token, for as long
   as it takes.

6. **Enroll it.** On the page of the cluster in the console, under **Enroll a broker**, choose
   **Issue token**. The console shows three commands. Look that `kubectl` points at this
   cluster, since the first broker to enroll decides which cluster it is. Then run the
   commands as they are shown. The last one has a URL that works once, so do not open it in a
   browser. It prints:

   ```text
   secret/holos-broker-provisioning serverside-applied
   ```

7. **Look at the broker.** Each condition has to be `True`:

   ```sh
   kubectl -n holos-system get configmap holos-broker-status -o jsonpath='{.data.status\.json}'
   ```

   The page of the cluster in the console says **Managed** and **Connected**. The Secret
   `holos-broker-provisioning` is empty again, as it should be: the broker deletes the token
   that it used.

8. **Claim a project** in the console, as a person whom your policy allows. To use the
   project, that person also needs
   [a sign-in on the cluster](getting-started.md#4-give-the-product-engineer-a-sign-in-on-the-cluster)
   with the same email address. The project's state reaches **Ready**.
   [The signal that it works](platform-broker.md#the-signal-that-it-works) and
   [Troubleshooting](platform-broker.md#troubleshooting) help when it does not.

The broker keeps its identity on a volume of 1 GiB of the default StorageClass. When the
volume is lost, issue a new token. [On a cluster with no volume, or on
GKE](packages.md#on-a-cluster-with-no-volume-or-on-gke), it can keep it in a Secret.

## 8. Upgrade, and go back

While the first number is 0, a version with another second number, such as v0.6 after v0.5, can
need changes in your files, and its notes say which. A version with only another third number
needs none.

**`artifacts` v0.6.0 moves the broker to the namespace `holos-system`.** A cluster that has a
broker from an earlier version needs a new token from the console, so read
[Move a broker to holos-system](platform-broker.md#move-a-broker-to-holos-system) before you
take it.

**`artifacts` v0.9.0 has the shared interface of the packages under a new name,**
`packages.holos.run/shape` in place of `packages.holos.run/package`. When you come from an older one:

1. In `holos/cue.mod/holos.keys`, change the path `packages.holos.run/package` to
   `packages.holos.run/shape`. The key is the same.
2. Raise all packages in one change, those of the Holos foundation too, if you have any.
3. After the `cue mod get` below, run `cue mod tidy` in `holos/`. It takes `packages.holos.run/package`
   out of `module.cue`. In a site directory, delete that line by hand instead.

Its notes, and those of v0.7.0, name two forms that a site with patches has to change.

**On a laptop cluster, sites can stop while you check and render.** `holos module check` and
`holos/render.sh` use all CPUs of the machine that they run on. When the cluster runs on it
too, its sites can fail to open until both end. With 6 CPUs, a site was down for about 3
minutes during the check. It came back by itself, and stayed up through the sync. The check
and the render need no cluster, so you can run them in a clone on another machine, and push
from there.

See what is new, and take the new `artifacts`. That raises the packages that it names too.
Put the version that you want in the second command:

```sh
cd holos
holos module outdated
cue mod get packages.holos.run/artifacts@v0.11.0
holos module check
cd ..
```

`v0.11.0` is the version that you have after step 5, so with it nothing changes. The check
gets the new modules, verifies them, and writes their lines in `holos.sum`.

**One package alone.** When you have no `artifacts`, name the package in its place, such as
`cue mod get packages.holos.run/api@v0.1.0`. When you have it, take the versions that it
names. `holos module outdated` can list a newer version of one package before a new
`artifacts` names it. You can take that one too, but the check then warns that the versions
were not tested together.

### Read the notes

Each package has its release notes in its file `CHANGELOG.md`, below the signature that the
check verified. They are not on GitHub. After `holos module check`, read them in the cache:

```sh
ls "$CUE_CACHE_DIR/mod/extract/packages.holos.run/"
cat "$CUE_CACHE_DIR/mod/extract/packages.holos.run/artifacts@v0.11.0/CHANGELOG.md"
```

Read those of each package that changes, from the version that you have to the new one. They
name the images, the changes of the CRDs, the new values, and whether the upgrade stops
anything.

### Render, and read the diff

When the notes of the broker name a new image, raise `holosBroker` in
`holos/pins/<cluster>.cue` too. The render refuses another version or digest. Then:

```sh
holos/render.sh
git diff --stat
git diff holos/deploy
```

The diff has each object that changes on the cluster, and nothing else changes there. When
the notes say that nothing on the cluster changes, `git diff holos/deploy` prints nothing,
and only `module.cue` and `holos.sum` in `holos/cue.mod/` differ. Commit the files and the
render in one commit, and push. Argo CD syncs it.

### When holos-api stays on the old version

A version of `api` can add a field to the kind `Capability`, and a version of `static-sites`
can set it, as v0.4.0 of both do with `details`. When one commit brings both, Argo CD compares the
new `Capability` with the definition that the cluster still has, which refuses the new field. The
Application `holos-api` then shows `Synced` and keeps the old version.

So look at the image that runs, not at `Synced`. It is the one that the render names:

```sh
kubectl -n holos-api get deployment holos-api \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'
```

If it is the old one, sync the definition alone. Then make Argo CD compare again:

```sh
kubectl -n argocd patch applications.argoproj.io holos-api --type merge -p '{"operation":
  {"sync":{"syncOptions":["ServerSideApply=true"],"resources":[{"group":"apiextensions.k8s.io",
  "kind":"CustomResourceDefinition","name":"capabilities.api.holos.run"}]}}}'
kubectl wait crd/capabilities.api.holos.run --for=condition=Established
sleep 15
kubectl -n argocd annotate applications.argoproj.io holos-api \
  argocd.argoproj.io/refresh=hard --overwrite
```

Argo CD syncs the rest within a minute.

### Go back

Revert that commit, and push:

```sh
git revert <commit>
git push origin HEAD
```

That brings back the versions, their hashes and the render together, so you need no new
render. The older CRDs come back too. So first read the line **CRDs** in the notes of the
version that you leave.

### Turn one off

[Turn one package off](packages.md#turn-one-package-off) says how, and what to do first.
[Uninstall](platform-broker.md#uninstall) is for the broker. To delete a whole
laptop cluster, see [Take it all away](#10-take-it-all-away).

## 9. Without a network, or from your own mirror

**The modules.** Copy the versions that you pin to your own registry, signatures too. Run
this in `holos/`, after you log in to that registry:

```sh
cue mod mirror --mod --to packages.holos.run=registry.example.com/holos-run
export CUE_REGISTRY=packages.holos.run=registry.example.com/holos-run
holos module check
```

The registry has to support the referrers of OCI 1.1, which hold the signatures. You need no
trust in it, since the check verifies what it serves.

**A render with no network.** Run `holos module check` once with the network. After that
`holos/render.sh` works without one, as long as the modules stay in `CUE_CACHE_DIR`.

**The images.** The notes of each package name its images. Copy each one by its digest, with
its tag. This is the one of the Holos API, with
[crane](https://github.com/google/go-containerregistry/blob/main/cmd/crane/README.md):

```sh
crane copy ghcr.io/holos-run/holos-api@sha256:d21fa16a25526e00724db22ae03d72041791bfaadd06e4dad61c2ce995f4004d registry.example.com/holos-api:v0.1.1
```

Then name your repositories in the call, in `components/artifacts.cue`. Add the line of the
broker only when the cluster runs it:

```cue
		artifacts.#MetaPackage & {config: Packages.artifacts & {packages: {
			api: config: image: repository:            "registry.example.com/holos-api"
			actors: config: image: repository:         "registry.example.com/actors"
			"static-sites": config: image: repository: "registry.example.com/static-site-server"
			broker: config: image: repository:         "registry.example.com/holos-broker"
		}}}
```

The tag and the digest still come from the package. [Use a copy of the
image](packages.md#use-a-copy-of-the-image) has the login, and what a mirror means for the
broker's emergency update.

## 10. Take it all away

This deletes a laptop cluster and all that is on it, and takes it out of the console. To
keep a cluster and remove only the broker, follow
[Uninstall](platform-broker.md#uninstall).

### In the console

Do this first, while the cluster runs, since the broker has to answer the release. Leave it
out when you skipped step 7.

1. **Release each project.** On the project's page, under **Clusters**, choose **Release**,
   and type the ID of the cluster. An owner of the project or of the organization can. Wait
   until the state goes from **Releasing** to **Released**.
2. **Delete the project**, if you do not need it on another cluster. The button is at the end
   of the project's page. The ID stays taken.
3. **Return the cluster to unmanaged.** On the cluster's page, under **Broker**, choose
   **Return to unmanaged**, and type the ID of the cluster. A Cluster Admin or an Owner can.
4. **Delete the cluster.** In the list under **Clusters**, choose the bin at the end of its
   row. The person who registered the cluster can, and an Owner. You can register the same
   ID again later.

**When the cluster is already gone**, a release stays at **Releasing**, because no broker
answers it, and the console refuses to delete the project and the cluster. Do step 3 first.
It needs no broker, and it finishes each release that waits. Then do the others.

### On your machine

From the root of your clone:

```sh
./tidepool.sh down -cluster tidepool-large
```

It asks for no confirmation. It removes the containers, volumes and network of the cluster,
its image registry, its logins for `kubectl`, and its state directory with its secrets. Then
it prints the commands that take back what the cluster changed on your machine: the root
certificate that it trusts, the line in `/etc/hosts` and the kernel parameters. Run each one
as it is printed. Most need `sudo`, but the one for the browser's certificate store must run
as yourself.

Two Docker images stay, `ghcr.io/siderolabs/talos` and `registry`, about 370 MB. If no other
cluster uses them, find their IDs with `docker image ls` and remove each with
`docker image rm <image ID>`.

Your fork stays as it is. Delete it, and any deploy key that you made for it, on GitHub.
