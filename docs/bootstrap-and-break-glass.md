---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Bootstrap and break-glass for a cluster that promotes

This runbook is for a platform owner. It covers a cluster whose Argo CD
syncs its own `trusted` organization and not git: marina, cut over on
2026-12-08 (the Attested_Promotion planning project, its item
cut-marina-over-to-its-trusted-artifact; Cutover from git, below), and
shipyard, which runs the render worker that promotes it (its item
move-shipyard-the-way-marina-moved; The cluster that runs the worker,
below). It says:

- how a fix reaches the cluster when shipyard, Temporal or the render worker
  is down (Break-glass);
- how to point the cluster at an artifact by hand when Kargo is broken
  (Direct pin);
- how to go back to an older artifact and stay there (Rollback), and how
  to remove a tag that should not be in `trusted` (A rogue tag);
- where the site directory is, which clusters render with it, and how a
  laptop gets the same signed commit of it the worker reads (Where the
  site is);
- how a rebuilt cluster reaches its first trusted artifact (Bootstrap);
- how a cluster that syncs git moves to its trusted artifacts, and back
  (Cutover from git, Back to git);
- what is different on shipyard, where a promotion can break the worker,
  Temporal or Kargo that promote it (The cluster that runs the worker).

The cluster's Kargo makes `Freight` of any tag of cmd/render's form in
`trusted/apps`, attested or not, but the check before the sync
(`promotion-registry.md`, The check before the sync) lets an `Application`
sync only a digest that the worker or break-glass attested for the
cluster. So a `Promotion` of an artifact anyone else pushed fails at
`argocd-update`, and the root keeps its digest. The check is a Kyverno
webhook that fails closed: while Kyverno or Quay is down, no promotion and
no change of an `Application`'s source can land, and The check before the
sync, below, says how a platform owner lifts it.

Break-glass runs the same Go commands the worker runs, `cmd/render` and
`cmd/promote`, from a platform owner's machine on the garage network, with
a key of its own that the gates accept and the attestation records
(Attested_Promotion, interview Q16). Nothing in it skips a gate: the commit
must still be signed, on `main`'s first-parent line and newer than the last
one promoted, and its render must be the committed render, or, for a
cluster that renders with a site directory, the committed render with
only its example values replaced by values of a signed commit of the site
(Where the site is, below).

[`render-worker.md`](render-worker.md) is the worker's runbook, and
[`promotion-registry.md`](promotion-registry.md) says what the two
organizations hold. The variables are those of `holos/README.md`, Before you
start, with `cluster=marina`; `domain` is the cluster's ingress domain and
`root_ca` the file its private root is exported to.

The commands are bash. The machine needs `git`, Go at the version `go.mod`
asks for, `kubectl`, `jq`, `oras`, `curl`, and, for `cmd/promote`, `gpg`
and `gh` on PATH, and `cue`, which `holos/tools.sh` installs. Break-glass
itself does not run `cosign`: `cmd/promote` writes, signs and verifies the
attestation itself, in Go (`cmd/promote/attest.go`). Checking an attestation by hand, as step 4 and
`promotion-registry.md` do, needs `cosign` v3, which `holos/tools.sh` does
not install: take the release for the machine from
<https://github.com/sigstore/cosign/releases> (v3.1.6 was used on
2026-12-08), check it against the release's `cosign_checksums.txt`, and put
it on PATH. The `oras` check in step 4 needs no cosign.

## Where the credentials are

| What | Where | Never on |
| --- | --- | --- |
| Break-glass's cosign key pair: `cosign.key`, `cosign.password`, `cosign.pub` | `~/.config/holos/breakglass/` on the platform owner's machine, the directory mode 0700 and the files 0600 | shipyard, any cluster, git |
| Break-glass's public key | `holos/attestation-keys/breakglass.pub`, which `cmd/promote` reads from `main`'s head | |
| The `candidates+breakglass` and `trusted+breakglass` tokens | the Secrets `seabank-prj-platform/candidates-breakglass` and `trusted-breakglass` on the target cluster, which its holos-controller writes | shipyard, and disk beyond one run |
| The target's admin kubeconfig | `~/.config/holos/talos/$cluster/kubeconfig` | |
| The target's private root | `$root_ca` | |

The robots' tokens are read from the target with its admin kubeconfig when
break-glass runs, into a temporary directory that the run removes, so they
are never copied to shipyard and never kept. A rebuilt cluster's
controller makes new tokens, and this reads whichever are current. The
key's password lies beside the key, so the key's encryption protects
nothing at rest there: the machine's own access control is what keeps it.

Break-glass needs the target's API server and its Quay. When Quay is down,
nothing can be promoted, and the cluster can still be fixed by applying the
render of a component by hand, as Bootstrap Argo CD in `holos/README.md`
applies one: the committed render, or, for a cluster that renders with a
site directory, a render with the site directory (Where the site is,
below), never the committed tree, which holds example values for it. When GitHub is down, promote's main-head gate
cannot read `main`, so break-glass refuses; Direct pin, below, needs only
an artifact already in `trusted`.

## Where the site is

A cluster can keep its real values, its addresses and names, in a site
directory outside the distro, and example values in the distro
([`sites.md`](sites.md)). The garage's site directory is the private
repository holos-run/garage-site. Its `cue/site.cue` lists, in `site:
clusters`, the clusters it sets values for, and the render worker renders
each target in `renderWorkers.shipyard.sites` (`holos/render-targets.cue`)
with it ([`render-worker.md`](render-worker.md), The site). Today both
name marina, shipyard, treasury and ate1. The own values of the first two
are example defaults in `holos/clusters.cue`. The site owns treasury and
ate1: the definition of each, its pins (`cue/pins/<cluster>.cue`) and its
committed render (`deploy/clusters/<cluster>/`) are in the site directory, and
none is here. Every other garage cluster still renders
from the distro alone, until its values move to the site.

For a cluster the site lists, every step below that renders, renders with
the site directory, and every step that applies rendered manifests applies
that render: its committed tree under `holos/deploy/clusters/<cluster>/`
holds example addresses, and applying it would point the load balancer
and the gateway at example addresses. A cluster the site does not list renders and applies as before,
from the committed tree. The commands below choose by the site's list, so
they are the same for both.
Its trusted tags tell the two apart too: a render with a site is tagged
`<count>.<site count>-<time>-<hash>-<site hash>`, one without
`<count>-<time>-<hash>`.

The site's values are private: render with it only into a temporary
directory outside the distro's checkout (`cmd/render` refuses one inside),
and remove the render when done. Never commit, paste or attach a file of
it.

**Getting it.** The site is private, so the laptop needs read access to
holos-run/garage-site, as a member of the organization with it. Clone it
whole, not shallow, outside the distro's checkout: a site render's tag
counts the site's commits, and promote reads the site's history from the
clone. Break-glass, step 2, clones it into `$work/site`:

```bash
gh repo clone holos-run/garage-site "$work/site"
git -C "$work/site" fetch origin
site_rev=$(git -C "$work/site" rev-parse origin/main)
git -C "$work/site" -c advice.detachedHead=false checkout --detach "$site_rev"
```

**The commit.** The worker renders with the site's `main` head and the one
distro commit that head names in its file `distro.commit`, so break-glass and
a bootstrap do too: `$site_rev` above, and `$rev` in Break-glass, step 2.
Never take the distro's `main` head for a cluster the site lists: promote
refuses any commit but the pin (`site-pin`). A promotion's floor requires the site commit to descend from the
last promoted's, which a head of `main` does. The tag of the `Freight` the
cluster's `Stage` runs names the site commit it was rendered with, as its
last field, the first 12 hex digits of its hash. To see whether the site
moved since, with `KUBECONFIG` the cluster's:

```bash
tag=$(kubectl -n seabank-promotion get stage "$cluster" -o json |
  jq -r '.status.freightHistory[0].items[].images[0].tag')
echo "$tag"
case $tag in
  *.*-*-*-*) git -C "$work/site" log --oneline "${tag##*-}..$site_rev" ;;
  *) echo "a render without the site: no site commit to compare" ;;
esac
```

A tag with a site has two counts, `<count>.<site count>`, and ends with the
site hash; `git log` then lists the site commits since, nothing if it has
not moved. A plain tag, `<count>-<time>-<hash>`, has no site hash: the
cluster has not yet run a render with the site, so there is nothing to
compare, and its last field is the distro's hash, never the site's.

**Its signature.** The worker's promote refuses a site commit that is not
signed by a key in `holos/signing-keys/` at the distro's `main`, or not on
the first-parent line of the site's `main`. Break-glass, step 2, checks the
site commit and the distro commit before anything renders, and before it
reads the site's list of clusters, with the same gates the worker runs
first, `promote check-source`, which reads the site's signature with a
keyring of those keys alone (`signed-commit` and `site-signed-commit`) and
that the site commit pins the distro commit (`site-pin`), so no key of the laptop's own keyring is trusted. It runs the distro commit's
own `cmd/promote`, so it trusts that commit's code (Break-glass, step 2).

**`HOLOS_SITE_DIR`.** Do not export it in the shell of these steps:
`cmd/render` reads it as `--site-dir`, so with it set, `cmd/render
--cluster` of a cluster the site does not list, such as tidepool, is
refused (`--cluster tidepool is not one of the site's clusters`). The steps pass
`--site-dir` and `talosvm -site-dir` by hand instead.

## Break-glass

Use it when the worker cannot promote a commit that `main` holds: shipyard,
its Temporal or the worker is down, or the worker's key or tokens are
broken. Merge the fix to `main` first, signed, as any change: the gates
refuse a commit that is not on `main`'s first-parent line. For a cluster the
site lists, a fix in the distro also needs a signed commit on the site's `main`
that moves `distro.commit` to it, with the site's own renders made again
(`render/render-site` there).

### 1. Stop the worker, if it runs

Run one promotion per cluster at a time: two at once can both pass the
floor before either copies (`render-worker.md`, The workflow). If shipyard
is up, stop the worker. Argo CD would scale it up again, so stop its
automated sync first, and the root's, whose self-heal would put the
`render-worker` Application's policy back:

```sh
export KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig
kubectl -n argocd patch applications.argoproj.io argocd-apps --type json \
  -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]'
kubectl -n argocd patch applications.argoproj.io render-worker --type json \
  -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]'
kubectl -n seabank-render scale deploy/render-worker-promote --replicas 0
kubectl -n seabank-render wait pod -l app=render-worker-promote --for=delete --timeout=5m
kubectl -n seabank-render get pods -l app=render-worker-promote
```

The `wait` is for the pod to be gone, not only scaled: a pod that is
stopping can still finish an activity. The last command prints `No
resources found`.

While it is stopped, a push to the site's `main` still reaches the hook,
which signals `promote-<cluster>`; the workflow waits in Temporal for a
worker, and so do the polls. Nothing is lost: when the worker is back, it
renders the site's head with the distro commit it pins, and finds the pair
already promoted if break-glass promoted it.

### 2. Set up the shell

Everything from here to step 4 runs in one bash shell, which holds the
variables and a temporary directory, `$work`, that its trap removes when
the shell exits. The steps use bash arrays, so start `bash` first if your
shell is another, such as zsh:

```bash
bash
```

Work from a clean, full clone at the commit to promote, never a working
copy with changes: `cmd/render` refuses a dirty or shallow checkout, and
renders the commit checked out. Clone the site first, whole, at its `main`
head, `site_rev` (Where the site is, above), whatever the cluster: it is
private, so this needs read access to holos-run/garage-site. `rev` is the
distro commit to promote, the one the site commit pins. Nothing of it runs
before the block has found it on the first-parent line of the distro's `main`:
GitHub also serves the commits of strangers' forks by hash. `holos/tools.sh
bin` then puts `cue` on PATH for promote's pins gate:

```bash
cluster=marina
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem
bg=$HOME/.config/holos/breakglass
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
unset HOLOS_SITE_DIR

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
chmod 700 "$work"
gh repo clone holos-run/garage-site "$work/site"
git -C "$work/site" fetch origin
site_rev=$(git -C "$work/site" rev-parse origin/main)
git -C "$work/site" -c advice.detachedHead=false checkout --detach "$site_rev"

git clone https://github.com/holos-run/distro.git "$work/distro"
cd "$work/distro"
rev=$(git -C "$work/site" show "$site_rev:distro.commit")
git rev-list --first-parent origin/main > "$work/main-line"
grep -qxF -e "${rev:-none}" "$work/main-line" ||
  { echo "the site's distro.commit is not on the distro's main: stop here" >&2; exit 1; }
git -c advice.detachedHead=false checkout --detach "$rev"
holos/tools.sh
export PATH="$(holos/tools.sh bin):$PATH"
```

Check both commits with the worker's first gates, `promote check-source`:
each signed by a key of `holos/signing-keys/` at `main`, each on its
`main`'s first-parent line, and the site commit pins the distro commit. It
always checks the site commit, whatever the
cluster, since the next block reads the site's list of clusters from that
commit, and stops the shell unless every gate passed:

```bash
site_flags=(--site-source ssh://git@github.com/holos-run/garage-site.git
  --site "$work/site" --site-main origin/main)
go run ./cmd/promote check-source --source https://github.com/holos-run/distro.git \
  --revision "$rev" "${site_flags[@]}" --site-revision "$site_rev" > "$work/check-source.json"
jq '{passed, gates: [.gates[] | {gate, passed}]}' "$work/check-source.json"
[ "$(jq -r .passed "$work/check-source.json")" = true ] ||
  { echo "check-source refused: stop here" >&2; exit 1; }
```

It lists six gates, `main-head`, `signed-commit`, `on-main`,
`site-signed-commit`, `site-on-main` and `site-pin`, each `true`. `--site-source` is
the URL the worker's configuration gives, which the attestation records,
and promote reads nothing from it: it reads the site's history from the
clone, and `--site-main` there is the head just fetched.

On a laptop this check is weaker than the worker's. The worker runs
check-source from its own image before a render Job runs the commit's
code; here `holos/tools.sh`, `cue` and `go run ./cmd/promote` are already
the commit's own code, so the laptop trusts the binary of the commit it
checks. What it adds is that a commit someone pushed by mistake, unsigned
or off `main`, stops here; it does not protect against a malicious commit
on `main`, which the signature on `main` is for.

Then choose by the site's list, from the commit just checked: a cluster
the site lists renders and promotes with the site, any other without, at the
distro's `main` head, which the block checks out and checks in its turn. A
failure to read the list stops the shell, rather than falling back to no
site:

```bash
clusters=$(cue export --out json -e site.clusters "$work/site/cue/site.cue") ||
  { echo "cannot read site.clusters from the site: stop here" >&2; exit 1; }
listed=$(jq --arg c "$cluster" \
  'if type == "array" then index($c) != null else error("not a list") end' <<<"$clusters") ||
  { echo "site.clusters is not a list: stop here" >&2; exit 1; }
render_site=() promote_site=()
if [ "$listed" = true ]; then
  render_site=(--site-dir "$work/site")
  promote_site=("${site_flags[@]}")
else
  rev=$(git -C "$work/distro" rev-parse origin/main)
  git -C "$work/distro" -c advice.detachedHead=false checkout --detach "$rev"
  holos/tools.sh
  export PATH="$(holos/tools.sh bin):$PATH"
  go run ./cmd/promote check-source --source https://github.com/holos-run/distro.git \
    --revision "$rev" > "$work/check-source.json"
  [ "$(jq -r .passed "$work/check-source.json")" = true ] ||
    { echo "check-source refused: stop here" >&2; exit 1; }
fi
echo "site: ${render_site[*]:-none}"
```

It prints `site: --site-dir <the clone>` for marina, shipyard, treasury
and ate1, and `site: none` for a cluster the site does not list. A wrong choice still
fails closed later: `cmd/render --cluster` refuses a `--site-dir` whose site does not list the cluster,
and promote refuses a candidate without a site when given `--site-source`,
and one with a site when not.

### 3. Render the commit

The first command writes the break-glass robots' Docker configs, read from
the cluster for this run:

```bash
cd "$work/distro"
(umask 077
 for org in candidates trusted; do
   kubectl -n seabank-prj-platform get secret $org-breakglass \
     -o jsonpath='{.data.\.dockerconfigjson}' | base64 -d > "$work/$org.json"
 done)
SSL_CERT_FILE=$root_ca go run ./cmd/render --cluster $cluster "${render_site[@]}" \
  --registry-config "$work/candidates.json" > "$work/candidate.json"
jq '{revision, site: .site.revision, tag, components: .components.digest, apps: .apps.digest}' "$work/candidate.json"
```

`revision` must be `$rev`, and `site` `$site_rev` for a cluster the site
lists, or `null` for one it does not. A render with the site fails before
it pushes if a file of the cluster still holds an example value, and
names the file and line.

`--registry` is left out, so the render pushes to the cluster's own Quay,
`quay.$domain`, as the worker's does.

### 4. Promote it

```bash
cd "$work/distro"
COSIGN_PASSWORD=$(cat "$bg/cosign.password") SSL_CERT_FILE=$root_ca \
  go run ./cmd/promote --candidate "$work/candidate.json" --key "$bg/cosign.key" \
  --source https://github.com/holos-run/distro.git --registry quay.$domain \
  --candidates-registry-config "$work/candidates.json" \
  --trusted-registry-config "$work/trusted.json" "${promote_site[@]}" \
  --invocation "breakglass/$(id -un)/$(date -u +%Y%m%dT%H%M%SZ)" > "$work/promote.json"
jq '{builder, promoted, alreadyPromoted, last, refused: [.gates[] | select(.passed | not)]}' "$work/promote.json"
```

A cluster the site lists (marina, shipyard, treasury, ate1) is rendered and
promoted with the site, at the site's `main` head, which step 2's `render_site` and
`promote_site` add. A plain render of it is refused: once a render with the site was
promoted, the floor refuses one without, and promote refuses a candidate
without a site when it is given `--site-source`, and one with a site when
it is not. With the site, the `committed-render` gate lets the render
differ from the committed render only where that holds an example value,
by a value of the site commit, and its detail counts the values replaced:
0 while the site holds no value of the cluster's.

`builder` must read `breakglass`, and `last` names the floor it ordered
against, with the builder that promoted it. A
refusal names its gates; `render-worker.md`, A refused promotion, says
what fixes each. Add `--allow-no-floor` only where `trusted/apps` has no
tag yet, or no tag whose attestation verifies, which is Bootstrap, below,
or the first promotion after a worker key is removed rather than retired
(`promotion-registry.md`, Rotating a key).

Check the attestation in `trusted` from the apps artifact's referrers, as
anyone with a read credential can:

```sh
apps=$(jq -r .apps.digest "$work/candidate.json")
att=$(SSL_CERT_FILE=$root_ca oras discover --registry-config "$work/trusted.json" \
  --format json quay.$domain/trusted/apps@$apps | jq -r '.referrers[0].reference')
SSL_CERT_FILE=$root_ca oras pull --registry-config "$work/trusted.json" -o "$work/att" "$att"
jq -r .dsseEnvelope.payload "$work"/att/*.sigstore.json | base64 -d |
  jq '{subject, builder: .predicate.runDetails.builder.id, run: .predicate.buildDefinition.externalParameters}'
```

`builder` reads `https://holos.run/distro/promote/breakglass`.

Or with cosign, which reads a Docker config from a directory and the
private root from `SSL_CERT_FILE` (`promotion-registry.md`, The promote
step and its keys):

```sh
mkdir -m 700 "$work/docker" && cp "$work/trusted.json" "$work/docker/config.json"
DOCKER_CONFIG="$work/docker" SSL_CERT_FILE=$root_ca cosign verify-attestation \
  --key holos/attestation-keys/breakglass.pub --type slsaprovenance1 \
  --insecure-ignore-tlog quay.$domain/trusted/apps@$apps
```

The trap removes the clone, the robots' configs and the candidate when the
shell exits. For break-glass alone, close the shell now and check that
nothing is left (`ls -d "$work"` names no directory). In a bootstrap, keep
it open: Bootstrap's steps 5 to 8 run in it.

### 5. Start the worker again

shipyard's root syncs its own trusted apps artifact and does not manage
itself, so put its automated policy back by hand, with a sync, whose walk
of the waves puts back render-worker's, whose self-heal scales the worker
to the rendered one replica. `rollout status` would return at once while
the Deployment still asks for 0 replicas, so the loop waits for the
replica the root's sync puts back to be ready:

```sh
export KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig
kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
  "spec":{"syncPolicy":{"automated":{"prune":true,"selfHeal":true}}},
  "operation":{"initiatedBy":{"username":"break-glass"},
    "sync":{"prune":true,"syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
until [ "$(kubectl -n seabank-render get deploy render-worker-promote \
  -o jsonpath='{.status.readyReplicas}')" = 1 ]; do sleep 10; done
kubectl -n argocd get applications.argoproj.io argocd-apps render-worker \
  -o custom-columns='NAME:.metadata.name,AUTO:.spec.syncPolicy.automated,SYNC:.status.sync.status'
```

The root's sync walks every wave, so `render-worker` is back within a few
minutes: wait until both show `prune:true selfHeal:true` and `Synced`.
Before shipyard's cutover its root synced git and managed itself, and the
sync alone put its policy back; the patch of the policy above is harmless
there too.

The worker then runs what waited for it. For the commit break-glass
promoted, `promote` answers `alreadyPromoted: true` and copies nothing
(`render-worker.md`, Reading what it did).

On a cluster with the check before the sync, the sync of a break-glass
artifact is slow: Kyverno caches a verification only when it succeeds, and
the policy tries the worker's key first, so every check of a break-glass
digest verifies and fails the worker's key again before the break-glass
key's cached result answers. Argo CD's server-side diff dry-runs each
changed child `Application` on every refresh of the root, and before the
`not-dry-run` condition each of those dry runs was checked too, so the
root's sync moved about one wave a minute: on marina, 56 minutes, against
five for a worker artifact. The check now skips dry runs, which write
nothing, and checks only the write the sync makes, so most of that time
should be gone; a dry run is admitted by the check but the same change is
refused when it is written. The `Stage`'s timeout stays at 20 minutes
rather than 60, so a promotion that stalls for another reason still shows
as an error soon: if a break-glass sync outlasts it, the `Promotion`
errors while the sync goes on; once the root is `Synced`, promote the same
`Freight` by hand (Rollback, step 3), which then succeeds within minutes.

## Direct pin

Use it when Kargo cannot promote: its controller or webhook is down, or a
`Stage` is broken. Point the root `Application` at a digest that `trusted`
already holds. A digest in `trusted` passed every gate when it was copied,
so the pin chooses among artifacts that were promoted, and adds none.

It runs in a shell of its own, with a read credential for `trusted` in a
temporary directory its trap removes. List what `trusted` holds, newest
last, and pick the apps tag, never one below the cluster's floor (Rollback,
Never below the Deny floor):

```sh
cluster=marina
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
pin=$(mktemp -d)
trap 'rm -rf "$pin"' EXIT
(umask 077
 kubectl -n seabank-prj-platform get secret trusted-breakglass \
   -o jsonpath='{.data.\.dockerconfigjson}' | base64 -d > "$pin/trusted.json")
export SSL_CERT_FILE=$root_ca
oras repo tags --registry-config "$pin/trusted.json" quay.$domain/trusted/apps | sort
oras resolve --registry-config "$pin/trusted.json" quay.$domain/trusted/apps:<tag>
```

Then, with the admin kubeconfig, set the target and ask for a sync of it in
one patch. The admin is `system:masters`, which the root's identity rule
admits; the digest must still have an attestation from a committed key,
which a digest in `trusted` that the worker or break-glass promoted has.
The `argocd app set argocd-apps --revision` variant that this page once
gave is refused: Argo CD's server writes as its own ServiceAccount, which
may sync the root but not change its spec.

```sh
kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
  "spec":{"source":{"targetRevision":"sha256:<digest>"}},
  "operation":{"initiatedBy":{"username":"break-glass"},
    "sync":{"revision":"sha256:<digest>",
      "syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
```

The patch changes the root's spec, so Kyverno checks the digest: while
Kyverno or Quay is down it is refused, and Kyverno's webhook must be lifted
first (The check before the sync, Lifting the webhook, below).

An `operation` names its own sync options, in place of the root's, so it
repeats both: without `RespectIgnoreDifferences`, the sync would put back
the fields the root ignores.

Nothing in Argo CD undoes the pin: the root is not rendered, so no
`Application` manages it, and its self-heal applies to its children, not
to itself. Check that no `Application` lists the root among its
resources; the command prints nothing:

```sh
kubectl -n argocd get applications.argoproj.io -o json | jq -r '.items[]
  | select(any(.status.resources[]?; .kind == "Application" and .name == "argocd-apps"))
  | .metadata.name'
```

A git root, as every cluster has before its cutover, prints
`argocd-apps`: it manages itself, and its self-heal would undo a pin.

Two things do move the root again. Kargo does not undo the pin by itself,
but its `Stage` reports `Unhealthy`, naming the root, whose revision is not
the `Freight`'s, and its next promotion moves the root. So once Kargo
works, freeze the `Stage` or promote the pinned artifact's `Freight`
(Rollback, below) before anything new reaches `trusted`, or Kargo promotes
the newest over the pin. And Bootstrap's step 8, run again, applies the
root at the digest it names, which resets the pin.

## Rollback

Kargo 1.12 has two ways to keep a `Stage` on an older `Freight`. Both were
run on marina (Run on 2026-12-08, below). The cluster's Kargo `Project` and
`Stage` are rendered by the kargo component (`Promotion.kargo`,
`holos/components/promotion.cue`): on marina the `Project`
`seabank-promotion`, its `Warehouse` `apps` and the `Stage` `marina`.

```sh
cluster=marina
project=seabank-promotion
stage=$cluster
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
```

### Never below the Deny floor

A cluster's floor, `promotion.floor` in its entry in `holos/clusters.cue`,
is the commit count of the change that turned its check before the sync
to refuse: `00000878` on marina, `00000897` on shipyard. An artifact
rendered below it was rendered with the check warning only, or with no
check, and is attested all the same, so promoting it again would turn the
check back to `Warn` without a word. Each `Warehouse` ignores every tag
below the floor (`ignoreTagsRegexes`, `Promotion.kargo.below`), and the
`Freight` below it was deleted on 2026-12-09. Do not roll back below the
floor, by a `Promotion`, a direct pin or Bootstrap: a fix that needs older
content is a new commit, promoted with the check refusing. A cluster that
moves its floor up, as a change that turns enforce on does, deletes its
`Freight` below the new floor in the same way:

```sh
floor=00000897
kubectl -n $project get freight -o json |
  jq -r --arg f $floor '.items[] | select(.images[0].tag < $f) | .metadata.name' |
  xargs -r kubectl -n $project delete freight
```

### Freeze, then promote the older Freight

1. **Freeze.** Turn auto-promotion off in the `Project`'s `ProjectConfig`.
   The `Stage` stops promoting new `Freight` at once, and while it is off,
   a `Promotion` by hand sets no hold.

   The `kargo` `Application` syncs the `ProjectConfig` with self-heal, but
   ignores `autoPromotionEnabled` in it, with `RespectIgnoreDifferences`
   (the kargo entry in `holos/registry.cue`), so neither self-heal nor a
   later sync of `kargo` puts it back. The patch holds until it is undone
   by hand. Check that the `Application` still ignores it before relying on
   that; the command prints the expression:

   ```sh
   kubectl -n argocd get applications.argoproj.io kargo -o json | jq -r '.spec.ignoreDifferences[]?
     | select(.kind == "ProjectConfig") | .jqPathExpressions[]'
   ```

   If it prints nothing, the `Application` would undo the freeze: stop its
   automated sync for the length of the freeze, and its parent's, the
   root, whose self-heal would put the child's policy back, as Break-glass,
   step 1, does on shipyard, with `kargo` in place of `render-worker`. The
   root does not need its automated sync while frozen: Kargo starts its
   syncs itself. Put both back when you unfreeze, as Break-glass, step 5,
   does.

   The patch finds the `Stage`'s entry by name and changes that entry
   alone, so the other entries of `promotionPolicies` stay:

   ```sh
   i=$(kubectl -n $project get projectconfig $project -o json |
     jq --arg s "$stage" '.spec.promotionPolicies | map(.stageSelector.name == $s or .stage == $s) | index(true)')
   [ "$i" != null ] &&
   kubectl -n $project patch projectconfig $project --type json -p \
     '[{"op":"replace","path":"/spec/promotionPolicies/'$i'/autoPromotionEnabled","value":false}]'
   ```

2. **Find the older Freight**, by its tag:

   ```sh
   kubectl -n $project get freight \
     -o 'custom-columns=NAME:.metadata.name,ALIAS:.alias,TAG:.images[0].tag,DIGEST:.images[0].digest'
   ```

   A `Warehouse` makes `Freight` of the newest tag it finds, so only tags
   that were the newest at some point have `Freight`. For a tag that has
   none, use Direct pin, above.

3. **Promote it.** In Kargo's web UI, `https://kargo.$domain`, which signs
   the platform's owners in through Keycloak, or with `kubectl`, which works
   while the UI or Keycloak is down. Kargo's webhook fills in the
   `Promotion`'s steps from the `Stage`, and replaces the name with its own,
   `<stage>.<id>.<freight>`.

   ```sh
   cat <<EOF | kubectl create -f -
   apiVersion: kargo.akuity.io/v1alpha1
   kind: Promotion
   metadata:
     generateName: rollback-
     namespace: $project
   spec:
     stage: $stage
     freight: <freight name>
   EOF
   kubectl -n $project get promotion
   ```

   The new one reads `Succeeded`.

New `Freight` keeps arriving and is not promoted while the freeze holds.

4. **Unfreeze only when the newest Freight is the one to run.** Turning
   auto-promotion on again promotes the newest `Freight` at the `Stage`'s
   next reconcile, which a refresh starts at once. So merge the fix first,
   let the worker promote it to `trusted`, and then unfreeze:

   ```sh
   kubectl -n $project patch projectconfig $project --type json -p \
     '[{"op":"replace","path":"/spec/promotionPolicies/'$i'/autoPromotionEnabled","value":true}]'
   kubectl -n $project annotate stage $stage kargo.akuity.io/refresh=$(date +%s) --overwrite
   ```

### A hold, without a freeze

With auto-promotion on, a `Promotion` by hand of `Freight` that is not the
`Stage`'s current candidate sets a hold: Kargo's webhook annotates it
`kargo.akuity.io/auto-promotion-hold`, and once it succeeds the `Stage`'s
`status.autoPromotionHolds` names it. New `Freight` is then not promoted.
A `Promotion` by hand of the current candidate, the newest `Freight`, lifts
the hold, and auto-promotion goes on from there. Turning auto-promotion off
clears every hold, so the two ways do not mix: a freeze that is lifted does
not bring a hold back.

```sh
kubectl -n $project get stage $stage -o jsonpath='{.status.effectiveAutoPromotionHolds}'
```

The freeze is the one to reach for first: it is a change to the
`ProjectConfig` that anyone reading it sees, and it holds whatever is
promoted next. The hold is lighter, and right for a short stay on an older
artifact while the fix is merged.

### A rogue tag

The `Warehouse` takes any tag of cmd/render's form in `trusted/apps`,
attested or not (`docs/promotion-registry.md`, Who can push to trusted).
A tag pushed there by anyone but the worker or break-glass becomes
`Freight`, and its `Promotion` fails at `argocd-update`, refused by the
check before the sync; the root keeps its digest. One whose count is above
the real ones, such as `99999999-20991231T000000Z-000000000000`, also stays
the newest for good, so the `Warehouse` makes no `Freight` of any real tag
after it, and promotion stalls until it is removed. Run on marina on
2026-12-08 (The check before the sync, the run, test 15).

1. Freeze the `Stage`, and promote the last good `Freight` (Freeze, then
   promote the older Freight, steps 1 to 3).
2. Delete the tag in Quay, as a platform owner in its UI, or with Quay's
   API, `DELETE /api/v1/repository/trusted/apps/tag/<tag>`, which removes
   the tag and leaves a manifest another tag names.
3. Delete the `Freight` the `Warehouse` made of it, by the tag:

   ```sh
   kubectl -n $project get freight \
     -o 'custom-columns=NAME:.metadata.name,TAG:.images[0].tag'
   kubectl -n $project delete freight <freight name>
   ```

4. Find out who could push it (`docs/promotion-registry.md`, Who can push
   to trusted), and rotate that token. Unfreeze once the newest tag in
   `trusted/apps` is the worker's, as step 4 of the freeze says.

## The check before the sync

`promotion-registry.md`, The check before the sync, says what the three
policies check and what they close. This is what a platform owner does
with them. On marina:

```sh
cluster=marina
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl get validatingadmissionpolicybinding trusted-application-sources kyverno-guard \
  -o custom-columns='NAME:.metadata.name,ACTIONS:.spec.validationActions'
kubectl get imagevalidatingpolicy trusted-artifacts-attested \
  -o jsonpath='{.status.conditionStatus.ready}{"\n"}'
kubectl get validatingwebhookconfiguration kyverno-resource-validating-webhook-cfg -o json |
  jq '.webhooks[] | {name, failurePolicy, matchConditions}'
```

The first prints `[Deny]` for both bindings and the second `true`. The
last must show the webhook
`ivpol.validate.kyverno.svc-fail-finegrained-trusted-artifacts-attested`,
`failurePolicy: Fail`, with the `matchConditions` `spec-changed`,
`request.operation == 'CREATE' || object.spec != oldObject.spec`, and
`not-dry-run`, `!(has(request.dryRun) && request.dryRun)`. Kyverno copies a
policy's conditions into its webhook only if every one compiles; without
them the API server would call Kyverno on every status write and every dry
run of Argo CD's server-side diff.

The changes below are a platform owner's, as `system:masters`: the guard,
`kyverno-guard`, refuses them to anyone else, Argo CD's sync of the root
aside, and keeps Kyverno at one replica or more for everyone but
`system:masters`.

### When Kyverno or Quay is down

While Kyverno's pods cannot answer and its `Deployment` still asks for
replicas, its webhook configuration stays and fails closed: every change of
an `Application`'s `spec` is refused, a promotion (Kargo changes the
root's), the root's sync of a new apps artifact into its children, a claim
owner's source edit, and Direct pin. Status writes, auto-sync and self-heal
at the current digests go on, and the shape policy holds. A `Promotion`
fails at `argocd-update`; the next one tries again. Nothing else is
refused: Kyverno's webhooks reach only `Application`s and Kyverno's own
kinds (holos/README.md, Kyverno).

While Quay is down, Kyverno cannot read an attestation, so the same
changes are refused. Argo CD stops too, with or without the policies: it
resolves each `Application`'s digest in Quay on every refresh, so every
`Application` reads `Unknown` with a `ComparisonError`, and self-heal waits
until Quay is back.

Scaling Kyverno to zero is the same: its webhook configuration stays, and
fails closed, with no pod to answer. Kyverno 1.20.0 deletes its webhook
configurations as it stops when its `Deployment` asks for zero replicas, but
its ClusterRole here leaves out the `deletecollection` it does that with, so
the deletion fails and is logged. Only a platform owner's deletion of the
configuration lifts the check, below. While Kyverno runs, it writes its
configuration back within a second of a change or a deletion.

If only a promotion would fix Kyverno, that promotion is refused too,
Kyverno's own `Application` with it. Do not exempt Kyverno's `Application`
from the policy: an exempt `Application` is a way around it. Lift the
webhook instead.

### Lifting the webhook

1. **Pause self-heal** of the `kyverno` `Application` and of the root, whose
   sync would put the child's policy back:

   ```sh
   for a in argocd-apps kyverno; do
     kubectl -n argocd patch applications.argoproj.io $a --type json \
       -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]'
   done
   ```

   Each patch changes a spec, so Kyverno checks it: the digests are
   attested, so it passes while Kyverno and Quay run. If the call fails,
   take step 2 first, then come back: once the configuration is gone
   nothing calls Kyverno. `kyverno`'s self-heal puts its replicas back
   until this step is done, so repeat step 2 after it.

2. **Stop Kyverno and delete its webhook configuration.** Scale the
   admission controller to zero, wait for its pods to go, and delete the
   configuration, which stays, failing closed, and which Kyverno would
   write back while a pod ran:

   ```sh
   kubectl -n kyverno scale deploy/kyverno-admission-controller --replicas 0
   kubectl -n kyverno wait pod -l app.kubernetes.io/component=admission-controller --for=delete --timeout=5m
   kubectl delete validatingwebhookconfiguration kyverno-resource-validating-webhook-cfg
   ```

   The shape policy and the guard still hold: only trusted digests, only
   Kargo, Argo CD's sync of the root and `system:masters` change a platform
   `Application`, and only `system:masters` keeps Kyverno at zero.

3. **Fix:** promote (a `Promotion` by hand, Rollback, step 3), pin
   (Direct pin), or apply the fix to Kyverno by hand.

4. **Start Kyverno.** Scale it back to three, and check that it wrote its
   configuration back with the `matchCondition` (the commands at the top of
   this section), which takes about a minute:

   ```sh
   kubectl -n kyverno scale deploy/kyverno-admission-controller --replicas 3
   until [ "$(kubectl -n kyverno get deploy kyverno-admission-controller \
     -o jsonpath='{.status.readyReplicas}')" = 3 ]; do sleep 10; done
   until kubectl get validatingwebhookconfiguration kyverno-resource-validating-webhook-cfg; do sleep 5; done
   ```

5. **Lift the pause.** An OCI root does not manage itself, so put its
   automated policy back by hand, with a sync, whose walk of the waves puts
   back `kyverno`'s. The patch changes the root's spec, so Kyverno checks
   it now that it runs again:

   ```sh
   kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
     "spec":{"syncPolicy":{"automated":{"prune":true,"selfHeal":true}}},
     "operation":{"initiatedBy":{"username":"break-glass"},
       "sync":{"prune":true,"syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
   kubectl -n argocd get applications.argoproj.io argocd-apps kyverno \
     -o custom-columns='NAME:.metadata.name,AUTO:.spec.syncPolicy.automated,SYNC:.status.sync.status'
   ```

   Wait for the sync to end, about four minutes, and both to show
   `prune:true selfHeal:true` and `Synced`.

### Rotating or revoking a key

Commit the new public key in `holos/attestation-keys/` (both the policy and
`cmd/promote` read it from there), and move the old one to
`holos/attestation-keys/retired/` (`promotion-registry.md`, Rotating a
key), where it still verifies what it attested, so a rotation changes
nothing that runs and needs nothing below. Remove a key only to revoke it,
when it was stolen: every artifact it attested stops verifying, which ends
the rollback horizon at the first promotion by a current key. After a revocation: the policy
checks an `Application` only when its `spec` changes, so the change does not
re-check what runs. Re-admit each `Application` by changing its `spec`: an
annotation does not; a no-op field such as `spec.info` does:

```sh
kubectl -n argocd get applications.argoproj.io -o name | while read a; do
  kubectl -n argocd patch $a --type merge -p '{"spec":{"info":[{"name":"admitted","value":"'$(date -u +%Y%m%dT%H%M%SZ)'"}]}}' ||
    echo "REFUSED $a"
done
```

The root's identity rule admits the admin. An `Application` that is refused
syncs a digest the remaining keys do not vouch for: promote a new commit
with a current key first. Remove the `info` entries afterwards the same way
(`"spec":{"info":null}`), which re-admits each once more.

## The cluster that runs the worker

shipyard promotes from its own `trusted` organization like marina, and it
also runs what promotes it: Temporal, the render worker and its hook, its
own Quay, Kargo, Argo CD and Kyverno. Each of them is a component like any
other, rendered into shipyard's artifacts and promoted by the worker and
shipyard's `Stage` `shipyard` in the `Project` `seabank-promotion`. So a
change to any of them reaches shipyard through the pipeline it changes,
and a bad one can stop that pipeline. This section says what still works
then, and what to reach for.

```sh
cluster=shipyard
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem
project=seabank-promotion
stage=$cluster
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
```

### What each fix needs

| Broken by the promotion | Promotes a new commit | Freeze and promote the previous Freight | Direct pin | Break-glass from a laptop | The procedure |
| --- | --- | --- | --- | --- | --- |
| The worker or its hook | no | yes | yes | yes | Rollback |
| Temporal | no | yes | yes | yes | Rollback; Forward-only migrations |
| Kargo | no | no | yes | renders and promotes; then pin | When Kargo is broken |
| Kyverno | no, while it refuses | after Lifting the webhook | after Lifting the webhook | after Lifting the webhook | Lifting the webhook |
| Argo CD | no | no | no | no | When Argo CD is broken |
| Quay, or what it stands on | no | no | no | no | When Quay is broken |

What Quay stands on, for Argo CD, Kargo and Kyverno to read `trusted`:
`rustfs`, its object storage; `cloudnative-pg`, its database; the ingress
gateway (`ingress-gateway`) and `istiod`, `ztunnel` and `istio-cni`, the
mesh it is served through; `cilium` and `cilium-resources`, the network and
the gateway's address; `coredns`; and `cert-manager`, `private-ca`,
`private-ca-bundle` and `trust-manager`, which issue Quay's certificate and
put the private root in front of every reader of `trusted`. A promotion
that breaks any of them breaks Quay for this purpose, and takes the Quay
procedure, with that component in place of `quay`.

Two rules hold for every row:

- **The fix source is the committed render.** What to apply by hand is the
  render of the component at the last good commit, the commit of the
  `Freight` the `Stage` ran before the bad one, in
  `holos/deploy/clusters/shipyard/components/<component>/`, from a clone
  checked out at that commit. It is what the last good artifact holds: the
  artifact is that directory's render, and its tree digest is checked
  against it at promotion (`promotion-registry.md`, The promote step and
  its keys). shipyard renders with the site directory, so when the last
  good `Freight`'s tag names a site commit, the fix source is instead the
  render of the last good pair, that commit and the site commit its tag
  names, with the site directory, as Bootstrap renders it (Where the site
  is, above): check out both, render with `--site-dir` into a directory
  outside the checkout, and apply from
  `<render directory>/clusters/shipyard/components/<component>/`. From the
  commit that made shipyard's addresses example defaults on, its
  committed tree holds example values for shipyard, so only the render
  with the site will do.
- **Back to git does not help.** The shape policy,
  `trusted-application-sources`, refuses any source but `trusted` for a
  platform `Application`, and it is
  a ValidatingAdmissionPolicy in the API server, so it holds with Kyverno,
  Quay and Argo CD all down and Lifting the webhook does not lift it. Back
  to git is a planned change, below, not a way out of an outage.

### The worker, its hook or Temporal

The worker, its hook and Temporal only make new artifacts. Nothing that
deploys what `trusted` already holds runs through them: Kargo's
`Warehouse` and `Stage`, Argo CD and Kyverno read `trusted` themselves. So
a promotion that breaks the worker or Temporal leaves every older `Freight`
promotable, and the fix is the rollback (Rollback, Freeze, then promote the
older Freight), exactly as on marina, with the variables above. Stop the
worker first, as Break-glass, step 1, does, and its hook the same way
(`deploy/render-hook` in `seabank-render-hook`), so the broken worker
cannot promote while you work. The rollback's sync of the root puts
`render-worker`'s automated policy back, as every sync of the root does
for every child, and its self-heal brings the worker and the hook back on
the older artifact. If `render-worker` still reads `OutOfSync` after the
`Promotion`, sync it by hand:

```sh
kubectl -n argocd patch applications.argoproj.io render-worker --type merge -p '{
  "operation":{"initiatedBy":{"username":"break-glass"},
    "sync":{"prune":true,"syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
```

Then merge the fix, let the worker, now running again, promote it,
unfreeze, and put the root's automated policy back (Break-glass, step 5).
A Temporal pin bump is the exception: see Forward-only migrations.

A fix that must be a new commit while the worker cannot promote is
Break-glass, from a platform owner's machine, with `cluster=shipyard`: its
step 1 stops the worker on shipyard, which is the target here too, and its
steps 3 and 4 render and promote with shipyard's break-glass robots and
the break-glass key. shipyard's `Warehouse` makes `Freight` of the tag,
and its `Stage` promotes it unless frozen. Break-glass needs GitHub,
shipyard's API server and shipyard's Quay; it needs no Temporal and no
worker.

### When Kargo is broken

Kargo cannot promote even the previous `Freight` when its own promotion
broke it. Three things make the order matter. Its validating webhooks fail
closed and its webhook server runs one replica, so while that server is
down or restarting every change to a Kargo object, a freeze among them, is
refused. An older Kargo, once pinned, still sees the bad `Freight` as the
newest, and auto-promotes it again unless the `Stage` is frozen. And a sync
of the root puts every child's automated policy back, `kargo`'s with it,
even while the root's own is off: the pin is such a sync, so a controller
scaled to zero before the pin comes back during it, on the older artifact
(seen in the rehearsal, below). So the `Stage` is frozen before the pin:

1. **Stop the controller.** Remove the automated policy of the root and of
   `kargo`, so neither puts the controller back before the pin, and scale
   the controller to zero:

   ```sh
   for a in argocd-apps kargo; do
     kubectl -n argocd patch applications.argoproj.io $a --type json \
       -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]'
   done
   kubectl -n kargo scale deploy/kargo-controller --replicas 0
   kubectl -n kargo wait pod -l app.kubernetes.io/component=controller --for=delete --timeout=5m
   ```

2. **Freeze** the `Stage` (Rollback, step 1). If the patch is refused
   because Kargo's webhook server does not answer, delete Kargo's webhook
   configurations, as a platform owner, and freeze again; the pin's sync
   writes them back from the older artifact:

   ```sh
   kubectl delete validatingwebhookconfiguration kargo
   kubectl delete mutatingwebhookconfiguration kargo
   ```

3. **Pin** the root to the last good digest (Direct pin, with the variables
   above). Its sync applies the older Kargo: its webhook server, its webhook
   configurations, and, since it puts `kargo`'s automated policy back, its
   controller, which finds the `Stage` frozen.
4. **Wait for the webhook server and the controller:**

   ```sh
   kubectl -n kargo rollout status deploy/kargo-webhooks-server --timeout=5m
   kubectl -n kargo rollout status deploy/kargo-controller --timeout=5m
   kubectl -n argocd get applications.argoproj.io kargo \
     -o custom-columns='NAME:.metadata.name,AUTO:.spec.syncPolicy.automated,SYNC:.status.sync.status'
   ```

5. **Line the Stage up and put the root's policy back.** Promote the pinned
   digest's `Freight` by hand (Rollback, step 3), so the `Stage` reads
   `Healthy` again, and put the root's automated policy back (Break-glass,
   step 5). Unfreeze once a fix is the newest `Freight`.

### When Argo CD is broken

A promotion that breaks Argo CD's sync leaves the root unable to move, and
self-heal is the trap: fix the broken component by hand while the root
still names the bad digest, and the children re-apply the broken render as
soon as Argo CD works again. So the root moves to the last good digest
before self-heal comes back, in this order:

1. **Pause** the automated policy of the root and of the broken child,
   `argocd` here (When Kargo is broken, step 1, with `argocd` in place of
   `kargo`, and without the scale). Each patch changes a spec, so Kyverno
   checks it; Quay and Kyverno are up, so it passes.
2. **Apply the last good committed render** of the component by hand, with
   Argo CD's field manager, as Bootstrap, step 2, applies a component (the
   rules above):

   ```bash
   git -C "$work/distro" checkout --detach <last good commit>
   cd "$work/distro/holos"
   d=deploy/clusters/shipyard/components
   apply argocd
   ```

   `apply` is Bootstrap, step 2's function. When the last good
   `Freight`'s tag names a site commit, `d` is instead a render with the
   site directory of the last good pair (the rules above), not the
   committed tree.

3. **Move the root to the last good digest:** freeze and promote the last
   good `Freight` (Rollback, steps 1 to 3) now that Argo CD syncs again, or
   pin it (Direct pin) if Kargo cannot.
4. **Restore the automated policies last**, the root's with a sync, as
   Break-glass, step 5, does; its walk of the waves puts the child's back.

### When Quay is broken

A promotion that breaks Quay, or anything it stands on (What each fix
needs, above), leaves every `Application` `Unknown`, `quay` among them,
since Argo CD reads each digest from Quay on every refresh (When Kyverno or
Quay is down). And with Quay down Kyverno cannot read an attestation, so it
refuses every change of a spec: the pause of an automated policy and a
direct pin among them. Self-heal is the same trap as for Argo CD, and a
loop here: once Quay is back, the children read the bad digest again and
re-apply the render that breaks Quay. So:

1. **Lift the webhook** (Lifting the webhook, steps 1 and 2): with Quay down
   the patches of step 1 are refused, so take step 2 first, then step 1.
2. **Pause** the automated policy of `quay`, or of the component that
   broke it; step 1 paused the root's:

   ```sh
   kubectl -n argocd patch applications.argoproj.io quay --type json \
     -p '[{"op":"remove","path":"/spec/syncPolicy/automated"}]'
   ```

3. **Apply the last good committed render** of that component by hand (When
   Argo CD is broken, step 2, with `quay` in place of `argocd`), and its
   hooks as Bootstrap, step 2, says.
4. **Wait for Quay** to answer for `trusted`:

   ```sh
   kubectl -n quay rollout status deploy/quay --timeout=10m
   oras resolve --registry-config "$pin/trusted.json" quay.$domain/trusted/apps:<last good tag>
   ```

   (`$pin/trusted.json` as Direct pin makes it.)
5. **Start Kyverno** (Lifting the webhook, step 4).
6. **Freeze and promote the last good `Freight`** (Rollback, steps 1 to 3).
   Kargo's change of the root is checked, and passes: the last good digest
   is attested, and Quay serves the attestation again.
7. **Lift the pause** (Lifting the webhook, step 5), which puts the root's
   policy back with a sync, whose walk of the waves puts back `quay`'s and
   `kyverno`'s.

The pause of step 2 and the hand apply of step 3 were run as a dry run on
shipyard on 2026-12-09 (Run on 2026-12-09, shipyard: the review's
rehearsal, below); Quay was not broken for it.

### Forward-only migrations

A rollback moves a component's pin back, and some components change their
data as they start, so an older version cannot run on the newer data:

- **Temporal**: its schema, which the server's schema job upgrades.
- **Quay**: its database, which Quay migrates as it starts.
- **cloudnative-pg**, at a PostgreSQL major version: a major upgrade is not
  reversible.
- **Keycloak**: its database, which it migrates as it starts.

Rolling such a pin back after the new version has run does not restore the
old state: fix forward instead, by a new commit, through Break-glass if
the worker cannot promote it, or restore the database and then roll back.
So before merging a change that bumps one of their pins in
`holos/pins/shipyard.cue`, take a logical backup of each database it
migrates, from its primary, to a platform owner's machine. They hold
credentials and every claim's data: keep them as the cluster's secrets are
kept, and delete them once the promotion is good.

```sh
for c in quay/quay-db/quay temporal/temporal-db/temporal temporal/temporal-db/temporal_visibility keycloak/keycloak-db/keycloak; do
  IFS=/ read -r ns cl db <<<"$c"
  p=$(kubectl -n $ns get pods -l cnpg.io/cluster=$cl,role=primary -o jsonpath='{.items[0].metadata.name}')
  (umask 077; kubectl -n $ns exec $p -c postgres -- pg_dump -Fc -d $db > "$backups/$cl-$db.dump")
done
```

shipyard's `cloudnative-pg` clusters have no object store and no volume
snapshots, so a `Backup` object cannot be made; the dump is the backup. To
restore one, stop what writes the database, and `pg_restore --clean -d
<db>` the dump in the primary through `kubectl exec -i`.

### What is promoted with what

A promotion of shipyard changes, in one sync of the root, the worker that
promoted it and the Kargo that promotes it:

- Kargo's `argocd-update` step waits for the root's sync. A sync that
  restarts Kargo's controller, or Argo CD's, can leave the `Promotion`
  `Errored` while the sync goes on to succeed, as an `argocd-cm` change
  does on marina. Once the root is `Synced`, promote the same `Freight` by
  hand (Rollback, step 3). On 2026-12-09 a promotion that replaced Kargo's
  controller pod (distro #379) succeeded all the same, in about four
  minutes.
- The worker's pod is replaced when its `Deployment` changes. A
  `promote-<cluster>` run in flight replays on the new pod, and a render
  `Job` it started finishes or is retried by the activity; the workflow
  joins every request made meanwhile (`render-worker.md`, The workflow).
- A rollback that moves the root back to an older `Freight` moves the
  worker, Temporal and Kargo back with everything else. An older worker
  runs the `promote` built into its older image, whose gates read `main`
  as it is now and the floor from `trusted`, so it promotes only commits
  newer than the last one promoted.
- Every sync of the root puts each child's automated policy back, even
  while the root's own is off, so a pause of a child holds only until the
  next promotion or pin. Break-glass's stop of the worker, step 1, ends at
  the `Stage`'s promotion of the break-glass `Freight`, which is when it
  is no longer needed; a pause that must outlast a sync is a freeze.
- A rollback never goes below the cluster's Deny floor (Rollback, Never
  below the Deny floor).

### The rehearsal

The self-hosting rollback was rehearsed twice on shipyard on 2026-12-09.
Before the cutover, on a throwaway Kargo `Project` that moved a test
`Application` (Run on 2026-12-09, shipyard). After a review, on the real
`Stage` `shipyard`, under `Deny`, with a change that moved the worker and
Kargo themselves (Run on 2026-12-09, shipyard: the review's rehearsal):

1. distro #379 added an annotation to the pod templates of
   `render-worker-promote` and `kargo-controller`, and the worker promoted
   it: the `Promotion` that replaced Kargo's own controller succeeded, in
   about four minutes.
2. With the worker and its hook stopped (Break-glass, step 1) and the
   `Stage` frozen, a `Promotion` by hand of the previous `Freight`, #378's,
   succeeded in 3 min 38 s. Kargo's controller went back to its old
   template during that promotion, and the worker to its own with
   `render-worker`'s sync.
3. With `kargo`'s automated policy off and its controller at zero, the root
   was pinned by `system:masters` to the newer digest and back, each in
   about 3 min 20 s, the check refusing throughout. The pin's sync put
   `kargo`'s automated policy back, and with it the controller, during the
   pin: which is why When Kargo is broken freezes before it pins.
4. Unfrozen, the `Stage` promoted #379's `Freight` again in 3 min 33 s, and
   the root's policy went back with a sync: 49 `Application`s `Synced` and
   `Healthy`, both pods on the new template.
5. Lifting the webhook, end to end, with the Quay procedure's pause of
   `quay` and a server-side dry run of its hand apply from the committed
   render: the check was off for about a minute, and the webhook came back
   `Fail` with both `matchConditions`.

None of it needed Temporal, and only step 4 needed the worker.

### A rebuilt shipyard

The worker's key, `seabank-render/promote-worker-key`, is on shipyard and
nowhere else, and never leaves it, so a rebuilt shipyard has none. Retire
the old public key and commit the new one (`promotion-registry.md`,
Rotating a key): the old key moves to
`holos/attestation-keys/retired/worker-<date>.pub`, where every cluster's
policy and `promote` still verify what it attested, so each cluster keeps
its floor and its rollback horizon, and the first promotion with the new
key needs no `--allow-no-floor`. Then bootstrap shipyard as Bootstrap
says, by break-glass from a laptop, since no worker runs until shipyard's
own Argo CD has synced it from shipyard's `trusted`. The laptop clones the
site as Where the site is says: `talosvm` reads shipyard's node network
from it, and the local render takes it, since the site lists shipyard. Copy the worker's
tokens of every target into its `seabank-render` again
(`promotion-registry.md`, Copying the worker's tokens to shipyard),
shipyard's own among them, and its hook's secret. A rebuilt shipyard's own
`trusted` is empty, so its first promotion is with `--allow-no-floor`
(Bootstrap).

## Bootstrap

A rebuilt cluster has an empty Quay, so its Argo CD cannot sync the
`trusted` organization it is meant to sync, and Kargo has nothing to
promote. The bootstrap applies what Quay needs from a local render, makes
the two organizations, promotes the first artifacts by break-glass with
`--allow-no-floor`, and applies the root `Application` on the apps
artifact. From then on Argo CD and Kargo take over, and they adopt what
was applied by hand, since every hand apply uses Argo CD's field manager.

The local render is, for a cluster the site lists, a render with the site
directory at the site's `main` head and the distro commit it pins, and for
any other the committed render at the distro's `main` head,
`holos/deploy/clusters/$cluster/components/` (Where the site is, above).
Use the same pair of commits for all of it: the first promotion is of that
pair, and every hand apply must be what the promoted artifact holds.

Run the whole bootstrap in one bash shell that stays open until step 8:
step 5 writes the candidate and the robots' configs into `$work`, and step
8 reads them. Start it with Break-glass, step 2, which sets the variables,
makes `$work`, clones the site at its `main` head as `$site_rev`, clones the
distro and checks out the commit the site pins as `$rev`, checks both commits,
and sets `listed` from the site's list, stopping the shell if it cannot.
Then make the local render and set `d`, the directory every hand apply
below reads, and `site`, which `talosvm` reads. The block refuses to go on
without step 2's `listed`, rather than fall back to the committed tree,
and stops if the render fails:

```bash
: "${listed:?run Break-glass, step 2, in this shell first}"
cd "$work/distro"
site=$work/site
if [ "$listed" = true ]; then
  go run ./cmd/render "${render_site[@]}" --out "$work/render" ||
    { echo "the render with the site failed: stop here" >&2; exit 1; }
  d=$work/render/clusters/$cluster/components
else
  d=$work/distro/holos/deploy/clusters/$cluster/components
fi
ls "$d/argocd-apps/application-quay.yaml"
```

The render with the site writes every cluster the site lists into
`$work/render/clusters/`, and fails, naming the file and line, if one of
their files still holds an example value. `d` is absolute, so it holds
from any directory, and no step below sets it again. Steps 1 and 2 then
run from `$work/distro/holos`, as Bootstrap Argo CD in `holos/README.md`
does, with this `d`: skip the block there that sets it.

1. **Build the cluster and bootstrap Argo CD as now.** `holos/README.md`,
   Adding a cluster, steps 8 and 9, and Bootstrap Argo CD as written, up to
   and including `state restore` on a rebuild, which brings back the
   private root, so `$root_ca` and shipyard's copy of it in
   `ClusterRoots` stay right. **Stop before the block that applies the
   AppProject and the root:** that root syncs git, which a promoting
   cluster does not.

   Every `talosvm` command of the build, and of a later step that runs
   one, takes the site directory: the garage's node network and each
   cluster's `talosvm.json` are only in the site, whether or not the
   site sets the cluster's render values, and `talosvm` refuses a Proxmox
   cluster without it. Pass `-site-dir "$site"` to each, from
   `$work/distro`, with the Proxmox credentials loaded. Bringing a cluster
   up, in `providers/talos/README.md`, is then:

   ```bash
   cd "$work/distro"
   set -a; . ~/.config/holos/proxmox.env; set +a
   go run ./providers/talos/cmd/talosvm create -cluster "$cluster" -site-dir "$site" -dry-run
   go run ./providers/talos/cmd/talosvm create -cluster "$cluster" -site-dir "$site"
   for a in $(go run ./providers/talos/cmd/talosvm list -cluster "$cluster" -site-dir "$site" -json | jq -r '.[].address'); do
     until talosctl get machinestatus -n "$a" --insecure >/dev/null 2>&1; do sleep 5; done
   done
   go run ./providers/talos/cmd/talosvm up -cluster "$cluster" -site-dir "$site"
   ```

   The wait loop is for new VMs alone, as that README says.

   The same holds for `gen`, `resize` and `restart`: `-site-dir "$site"`
   on each, never an exported `HOLOS_SITE_DIR` (Where the site is, above).
   Step 2's hand steps restart the workers for their trust (Trusting the
   root on the workers, under Quay in `holos/README.md`), and a rebuild
   that changes the workers' size resizes them:

   ```bash
   go run ./providers/talos/cmd/talosvm gen -cluster "$cluster" -site-dir "$site"
   go run ./providers/talos/cmd/talosvm restart -cluster "$cluster" -site-dir "$site" -dry-run
   go run ./providers/talos/cmd/talosvm restart -cluster "$cluster" -site-dir "$site"
   go run ./providers/talos/cmd/talosvm resize -cluster "$cluster" -site-dir "$site" -dry-run
   ```

2. **Apply what Quay needs, by hand, in registry order.** Every component
   up to `quay` in the cluster's `argocd-apps` waves, as the git root would
   create them, but the three step 1 applied, `cilium`, `coredns` and
   `argocd`. `cilium-resources`, at wave 1, is among them: it holds the
   load balancer's address pools and its L2 announcement, without which the
   ingress gateway gets no address and Quay cannot be reached. This lists
   them, from `$work/distro/holos`:

   ```bash
   cd "$work/distro/holos"
   : "${d:?set d as Bootstrap's opening block does}"
   wave() { sed -n 's/.*sync-wave: "\(-*[0-9]*\)".*/\1/p' "$d/argocd-apps/application-$1.yaml"; }
   q=$(wave quay)
   for f in "$d"/argocd-apps/application-*.yaml; do
     n=${f##*/application-}; n=${n%.yaml}
     echo "$(wave "$n") $n"
   done | sort -n | awk -v q="$q" '$1 <= q && $2 !~ /^(cilium|coredns|argocd)$/ {print $2}'
   ```

   On 2026-12-17 it listed 34 on marina and 31 on shipyard, from
   `cilium-resources` to `quay`, with `management-namespaces`, which step
   1 applied, again: a second apply changes nothing.

   Apply each in that order, the way Bootstrap Argo CD applies a
   component, with Argo CD's field manager: its namespace files first, then
   the rest of its directory but its Argo CD hooks. Apply it a second time
   where its directory holds a CRD and an object of that kind. Then wait
   until it is up, its Deployments and StatefulSets rolled out and its own
   resources Ready, before the next:

   ```bash
   apply() {
     local f c=$d/$1
     for f in "$c"/namespace-*.yaml; do
       [ -e "$f" ] && kubectl apply --server-side --field-manager=argocd-controller -f "$f"
     done
     for f in $(grep -L 'argocd.argoproj.io/hook:' "$c"/*.yaml); do
       kubectl apply --server-side --field-manager=argocd-controller -f "$f"
     done
   }
   hooks() { grep -l 'argocd.argoproj.io/hook:' "$d/$1"/*.yaml; }
   ```

   A hook is a Job that Argo CD runs after, or during, its component's
   sync, with the component up: today `job-rustfs-register` in `rustfs`,
   `job-instance-cabundle` and `job-realm-user-profile` in
   `keycloak-realm`, and `job-substrate-db-setup` in `substrate`
   (`hooks <component>` names them). Applied with the rest it would start
   before what it needs, and `rustfs-register` gives up after 600 s. So
   apply a component's hooks only once the component is up, and wait for
   each to complete. A hook that failed is deleted and applied again:

   ```bash
   for f in $(hooks rustfs); do
     kubectl apply --server-side --field-manager=argocd-controller -f "$f"
   done
   kubectl -n rustfs wait --for=condition=complete job/rustfs-register --timeout=15m
   ```

   If the Job reads `Failed`, `kubectl delete -f "$f"`, then apply it
   again.

   Argo CD replaces each hook Job at the component's first sync, which
   deletes it first (`hook-delete-policy: BeforeHookCreation`).

   Do the hand steps where Bootstrap Argo CD does them: restart
   `argocd-server` and `argocd-repo-server` once `private-ca-bundle` is
   applied and the `private-ca` ConfigMap exists (`holos/README.md`,
   Bootstrap Argo CD; distro #323); the key pools under Bringing Substrate
   up once `substrate` is applied, before its hook; and, with `quay`, the
   steps under Bringing Quay up and Trusting the root on the workers.

3. **The two organizations.** The quay component holds the `Organization`s
   `candidates` and `trusted` and their `Repository` records `components`
   and `apps`. A robot cannot make a repository by pushing, so the
   repositories must exist before anything is pushed
   (`promotion-registry.md`, What is there). `candidates` turns Ready with
   `RobotsReady` True here. `trusted` does not yet: `trusted+sync` is
   delivered into `seabank-promotion` too, under the kargo
   component's `ReferenceGrant`, which step 4 applies. So check the
   repositories and the Secrets break-glass needs, not `trusted`'s
   conditions:

   ```bash
   kubectl -n quay get organization candidates
   kubectl -n quay get repository
   kubectl -n seabank-prj-platform get secret candidates-breakglass trusted-breakglass
   ```

   `candidates` reads Ready with `RobotsReady` True, and the repositories
   are `components` and `apps`, in both organizations.

4. **Kargo.** Apply the `kargo` component as in step 2, but not the
   cluster's own `Project`, `ProjectConfig`, `Warehouse` and `Stage`, which
   the component renders beside the chart (`Promotion.kargo`): the root does
   not exist yet, and a `Stage` that promoted into no root would fail its
   first `Promotion`. The `Project`'s namespace is applied, since the pull
   robot's credential goes there.
   The `kargo` `Application` syncs them once the root makes it, in step 8.
   Its controller reads the private root once, at start, from the
   `private-ca` ConfigMap that trust-manager writes into `kargo`, which may
   come after the controller has started. Wait for the ConfigMap, then
   restart it:

   ```bash
   project=seabank-promotion stage=$cluster
   c=$d/kargo
   for f in "$c"/namespace-*.yaml; do
     kubectl apply --server-side --field-manager=argocd-controller -f "$f"
   done
   for f in $(grep -L -E '^kind: (Project|ProjectConfig|Warehouse|Stage)$' "$c"/*.yaml); do
     kubectl apply --server-side --field-manager=argocd-controller -f "$f"
   done
   until kubectl -n kargo get configmap private-ca >/dev/null 2>&1; do sleep 5; done
   kubectl -n kargo rollout restart deploy/kargo-controller
   kubectl -n kargo rollout status deploy/kargo-controller
   kubectl -n quay get organization trusted
   kubectl -n seabank-promotion get secret trusted-sync
   kubectl -n argocd get secret trusted-sync
   ```

   `trusted` now reads Ready with `RobotsReady` True.

5. **Promote the first artifacts by break-glass.** Break-glass, steps 3 and
   4, in this shell, for `$rev`, the commit of the local render, with
   `--allow-no-floor`: `trusted` is empty, so there is no floor to order
   against. Only the first promotion takes the flag. The worker needs no
   stopping here: until step 6 its copies of this cluster's robots are the
   old cluster's, which Quay refuses, so it can neither push a candidate
   nor promote one.

6. **Copy the worker's tokens to shipyard.** A rebuilt cluster's
   controller made new robots, so shipyard's copies are stale: copy them
   again and check them as `promotion-registry.md` says, Copying the
   worker's tokens to shipyard and Telling a copy is stale.

7. **Kargo's Project, Warehouse and Stage.** Nothing to apply. They are
   in the components artifact, in the `kargo` component's directory: the
   `Project` `seabank-promotion` and its namespace, its `ProjectConfig`,
   the `Warehouse` `apps` on `quay.$domain/trusted/apps`, which selects
   cmd/render's tags lexically, and the `Stage` `$cluster`, whose
   `argocd-update` sets both `desiredRevision` and `updateTargetRevision:
   true` on the root, or Kargo would sync the root without moving it
   (Attested_Promotion, prove-kargo-syncs-an-oci-artifact-by-digest-on-marina).
   The `kargo` `Application`, which the root makes in step 8, syncs them.
   The `Warehouse` then finds the tag step 5 promoted, and the `Stage`
   promotes its `Freight` into the root, which already runs it.

8. **The root.** The apps artifact holds every `Application` and
   `AppProject` of the cluster but the root, which the render no longer
   holds: Kargo moves the root, and a rendered root with self-heal would
   undo it. Apply the platform `AppProject` from the apps artifact first,
   since it is the one that allows `trusted/apps`, then the root on the
   apps digest from step 5. A claim's `Application` is the root's too, so
   the root must ignore what its `project-<claim>` ignores on it: the block
   copies those `ignoreDifferences` entries from the apps artifact, which
   holds none today. The block runs in a
   subshell with `set -euo pipefail`, so a missing digest, variable or file
   stops it before the root is applied, and the shell stays open:

   ```bash
   (set -euo pipefail
    : "${project:?}" "${stage:?}"
    apps=$(jq -r .apps.digest "$work/candidate.json")
    [[ $apps == sha256:?* ]] || { echo "no apps digest in $work/candidate.json" >&2; exit 1; }
    SSL_CERT_FILE=$root_ca oras pull --registry-config "$work/trusted.json" \
      -o "$work/apps" "quay.$domain/trusted/apps@$apps"
    tar -xzf "$work/apps/apps.tar.gz" -C "$work/apps"
    kubectl apply --server-side --field-manager=argocd-controller \
      -f "$work/apps/components/argocd-apps/appproject-platform.yaml"
    ignore=$(kubectl create --dry-run=client -o json -R -f "$work/apps/components" |
      jq -sc '[.[] | (.items // [.])[] | select(.kind == "Application")
        | .spec.ignoreDifferences[]? | select(.group == "argoproj.io" and .kind == "Application")]')
    kubectl apply --server-side --field-manager=bootstrap -f - <<EOF
   apiVersion: argoproj.io/v1alpha1
   kind: Application
   metadata:
     name: argocd-apps
     namespace: argocd
     annotations:
       kargo.akuity.io/authorized-stage: $project:$stage
   spec:
     project: platform
     destination:
       server: https://kubernetes.default.svc
     source:
       repoURL: oci://quay.$domain/trusted/apps
       path: .
       targetRevision: $apps
       directory:
         recurse: true
     ignoreDifferences: $ignore
     syncPolicy:
       automated:
         prune: true
         selfHeal: true
       retry:
         limit: 10
         backoff: {duration: 5s, factor: 2, maxDuration: 3m}
       syncOptions:
       - ServerSideApply=true
       - RespectIgnoreDifferences=true
   EOF
   )
   kubectl -n argocd get applications.argoproj.io -w
   ```

   The root keeps the name `argocd-apps`, so nothing the git root made is
   orphaned. It creates the `Application`s wave by wave, as the git root
   does, and each adopts what step 2 applied. The hand steps after `quay`,
   the kagent key and the projects', are as Bootstrap Argo CD says. This
   step is for a bootstrap alone: run again later, it sets the root back to
   step 5's digest, over Kargo's promotions and any direct pin.

   A claim's `AppProject` and `Application` come after every platform
   component: their waves are one and two past the last of the cluster's
   components (`ClaimWave`, `holos/components/project/claim.cue`), so
   `project-<claim>` has made the claim's namespace before the root
   creates them. The root does not wait on a claim's `Application` either:
   the Application health check (`holos/components/argocd`) reports one
   labelled `holos.run/project` `Healthy` to its parent, whatever its own
   state. So a claim that cannot sync on a rebuild, such as one whose
   image is not yet in the new Quay (hello-two's), shows as its own
   `Application`'s state and holds back neither the bootstrap nor any
   later promotion. Push its image and it syncs.

   On a cluster with `autoSync: false` (`#Cluster.autoSync`,
   `holos/clusters.cue`), whose `Application`s sync only by hand, the
   check also reports a platform component's `Application` that has no
   automated sync policy, and has been compared to the source its spec
   names now, `Healthy` to its parent when its own health is `Healthy` and
   it is `OutOfSync` (`manual: OutOfSync, waiting for a sync by hand`), or
   when it is `Missing`, `OutOfSync` and never synced (`manual: not yet
   synced by hand`). So a promotion's sync of the root applies each
   component's new `Application` and walks on, rather than waiting at its
   wave until someone syncs it, and the changes made by hand on the
   cluster stay until that person syncs the component. One compared to an
   earlier spec waits for the controller to compare again, a matter of
   seconds; one `Degraded`, `Progressing`, `Missing` after a sync, or with
   a sync running or failed holds the root as on any other cluster. The
   branch is in the `argocd` component, which a sync of the root does not
   apply, so it takes effect only once the cluster's `argocd`
   `Application` has been synced by hand: sync it before the first
   promotion.

   The root is applied as `system:masters` before either policy of the
   check before the sync exists: the root then makes the `kyverno`
   `Application`, which applies the shape policy at its first wave, then
   Kyverno, then the attestation policy. Every later change of an
   `Application`'s source is checked. Kyverno's admission controller reads
   the private root once, at start, from the `private-ca` ConfigMap: if its
   pods started before trust-manager wrote it into `kyverno`, restart it
   (`kubectl -n kyverno rollout restart deploy/kyverno-admission-controller`),
   or every check fails on Quay's certificate and refuses.

9. **Check.** Every `Application` reports a digest in `trusted` as its
   revision, the `Stage` is `Healthy`, and no `Application` reads git:

   ```sh
   kubectl -n argocd get applications.argoproj.io \
     -o custom-columns='NAME:.metadata.name,REPO:.spec.source.repoURL,REVISION:.status.sync.revision'
   kubectl -n argocd get applications.argoproj.io -o json |
     jq -r '.items[] | select(.spec.source.repoURL | startswith("oci://quay.'$domain'/trusted/") | not) | .metadata.name'
   kubectl -n $project get stage $stage
   kubectl -n $project get freight \
     -o 'custom-columns=NAME:.metadata.name,TAG:.images[0].tag,DIGEST:.images[0].digest'
   ```

   The second command prints nothing. Then check the policies, as The
   check before the sync says at its top.

   Then start the worker on shipyard, or check that it runs, and merge a
   commit: it reaches the cluster through the worker and Kargo.


## Cutover from git

How a running cluster that syncs git moves to its trusted artifacts with
nothing pruned and nothing re-created. Run on marina on 2026-12-08 (Run on
2026-12-08, below). It needs a tag in `trusted` for `main`'s head, which
the worker promotes on every merge, and the admin kubeconfig.

Every `Application` keeps its name, its namespace and its project, so only
its source changes, which Argo CD does in place: the objects it manages
keep their UIDs (Attested_Promotion,
prove-kargo-syncs-an-oci-artifact-by-digest-on-marina). The root keeps
the name `argocd-apps`. What moves is the claims: each claim's
`Application` and `AppProject` belong to `project-<claim>` under git and
to the root under the artifacts, and Argo CD tracks them by an annotation,
`argocd.argoproj.io/tracking-id`, that names the `Application` managing
them.

1. **Check the names.** Pull the apps artifact of the newest tag, in
   Direct pin's shell, whose listing gives the digest, and compare its
   `Application`s with the cluster's: the same names but `argocd-apps`,
   each in `argocd` with the same project. Take the claims' ignores from it
   too, as Bootstrap, step 8, does:

   ```sh
   apps=sha256:<digest of the newest tag in trusted/apps>
   oras pull --registry-config "$pin/trusted.json" -o "$pin/apps" "quay.$domain/trusted/apps@$apps"
   tar -xzf "$pin/apps/apps.tar.gz" -C "$pin/apps"
   kubectl create --dry-run=client -o json -R -f "$pin/apps/components" |
     jq -r '(.items // [.])[] | select(.kind == "Application") | "\(.metadata.name) \(.spec.project)"' | sort
   ignore=$(kubectl create --dry-run=client -o json -R -f "$pin/apps/components" |
     jq -sc '[.[] | (.items // [.])[] | select(.kind == "Application")
       | .spec.ignoreDifferences[]? | select(.group == "argoproj.io" and .kind == "Application")]')
   echo "$ignore"
   ```

2. **Switch the root, in one patch.** The git root lists itself, and its
   self-heal would undo any change to it while it syncs git, so one merge
   patch moves it to the apps artifact, turns off its automated sync for
   the cutover, drops its own tracking annotation, so no root lists it,
   and adds the `Stage`'s annotation and the claims' ignores (Bootstrap,
   step 8, says why). Then let the platform `AppProject` allow git and
   `trusted` both, until every child has moved:

   ```sh
   : "${apps:?}" "${ignore:?}"
   kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
     "metadata":{"annotations":{"argocd.argoproj.io/tracking-id":null,
       "argocd.argoproj.io/sync-wave":null,
       "kargo.akuity.io/authorized-stage":"'$project:$stage'"}},
     "spec":{"source":{"repoURL":"oci://quay.'$domain'/trusted/apps","path":".",
       "targetRevision":"'$apps'","directory":{"recurse":true}},
       "ignoreDifferences":'"$ignore"',
       "syncPolicy":{"automated":null,
         "syncOptions":["ServerSideApply=true","RespectIgnoreDifferences=true"]}}}'
   kubectl -n argocd patch appproject platform --type merge -p '{"spec":{"sourceRepos":[
     "https://github.com/holos-run/distro.git",
     "oci://quay.'$domain'/trusted/components","oci://quay.'$domain'/trusted/apps"]}}'
   ```

   `$apps` and `$ignore` are step 1's. Refresh the root and read its
   comparison: every child and `AppProject` `OutOfSync`, none with
   `requiresPruning`.

3. **Guard the claims and the `default` `AppProject`.** Mark each claim's
   `Application` and `AppProject` `Prune=false`, so neither the root nor
   `project-<claim>` deletes one while the two hand it over. The `default`
   `AppProject` moves too: under git the `argocd` `Application` manages it,
   and under the artifacts the root does, since the apps artifact holds
   every `AppProject`. Once `argocd` syncs the components artifact,
   `default` is not in its directory, and its automated prune would delete
   it; on shipyard's cutover it showed `requiresPruning` there, held by the
   mark:

   ```sh
   for c in $(kubectl -n argocd get appprojects -o name | sed 's|.*/||' | grep -v -x -e platform -e default); do
     kubectl -n argocd annotate application $c argocd.argoproj.io/sync-options=Prune=false
     kubectl -n argocd annotate appproject $c argocd.argoproj.io/sync-options=Prune=false
   done
   kubectl -n argocd annotate appproject default argocd.argoproj.io/sync-options=Prune=false
   ```

4. **Sync the root, without pruning,** every `Application` and the
   claims' `AppProject`s but not the platform's, which still allows git
   for the children not moved yet. The root walks the waves, and each
   child syncs its directory of the components artifact before the next
   wave starts.

   A claim's `AppProject` and `Application` come last, after every
   `project-<claim>` (at the 2026-12-08 run they were at waves -1 and 0,
   first). While `project-<claim>` still syncs git, its self-heal takes
   them back. Once it syncs the artifact, they are not in
   its directory, so it would prune them, which `Prune=false` stops; it
   stays `OutOfSync`, and the root waits on it. Hand each to the root as
   soon as its `project-<claim>` syncs the artifact:

   ```sh
   kubectl -n argocd annotate application $c --overwrite \
     argocd.argoproj.io/tracking-id=argocd-apps:argoproj.io/Application:argocd/$c
   kubectl -n argocd annotate appproject $c --overwrite \
     argocd.argoproj.io/tracking-id=argocd-apps:argoproj.io/AppProject:argocd/$c
   ```

   Hand `default` to the root the same way as soon as `argocd` syncs the
   artifact: the root waits on `argocd` while it is `OutOfSync`.

   ```sh
   kubectl -n argocd annotate appproject default --overwrite \
     argocd.argoproj.io/tracking-id=argocd-apps:argoproj.io/AppProject:argocd/default
   ```

5. **Sync the root again, without pruning,** whole: the claims'
   `Application`s and `AppProject`s move to the artifact, and the platform
   `AppProject` allows `trusted` alone.

6. **Hand the root to Kargo.** Put back its automated sync, with prune and
   self-heal, and remove the `Prune=false` marks, `default`'s among them. Then the kargo
   `Application` syncs the `Project`, `Warehouse` and `Stage`, the
   `Warehouse` finds the newest tag, and the `Stage` promotes it into the
   root. Check as Bootstrap, step 9.

### A cluster with autoSync false (ate1)

ate1 is worked on live, so it sets `autoSync: false` and
`promotion: autoPromote: false` (`cue/ate1.cue` of the garage's site): no `Application`
syncs on its own, and no `Freight` is promoted on its own. The cutover is
the one above, with these differences.

- **The `Stage` stays frozen, by design.** Its `ProjectConfig` renders
  `autoPromotionEnabled: false`, which the first sync of `kargo` creates.
  The `kargo` `Application` ignores the field (Rollback, Freeze), so a
  later render of it is not applied to the `ProjectConfig` that exists: to
  change it, patch it by hand as the freeze does. A new `Freight` waits
  until someone asks: each promotion is a `Promotion` made by hand, as in
  Rollback, Freeze, step 3, with the newest `Freight`, and nothing to
  unfreeze afterwards.
- **A Promotion syncs the root once.** Kargo's `argocd-update` starts the
  root's sync operation itself, as `kargo-controller`, whether or not the
  root has an automated sync, so the root needs none. A promotion is the
  request for that one sync.
- **The children sync only when asked.** The root's sync changes each
  child's source, but the child does not sync on its own. On a cluster with
  `autoSync: false`, Argo CD's health check for an `Application`
  (`argocd-cm`) counts a manual child that is `Healthy` and `OutOfSync`, or
  `Missing` and never synced, as `Healthy`, so the root's wave walk passes
  it: a promotion moves the root, and each child waits for someone to sync
  it, with Argo CD or with an `operation` patch. Sync `argocd` by hand
  before the first promotion, since the health check is in its
  `argocd-cm`; until then, the root waits on every `OutOfSync` child.
- **The check only warns, for good.** ate1 keeps `promotion: enforce:
  false` and has no floor (Jeff, 2026-12-18), so its owner can still point
  an `Application` at a branch or a chart, and change its sync settings,
  in Argo CD's UI. The check before the sync records and warns about every
  source that is not an attested digest of its `trusted` organization, and
  refuses none.
- **Step 6 leaves the root manual.** Remove the `Prune=false` marks, but
  do not put back the root's automated sync: the cutover's patch in step 2
  took it off, and on ate1 it stays off. Sync `kargo` by hand once it
  syncs the artifact, and check its `Project`, `Warehouse` and `Stage` as
  Bootstrap, step 9 does, except that the `Stage` promotes nothing until a
  `Promotion` is made by hand.

## Back to git

Written, not run. It is for a cluster the site directory does not list
(Where the site is, above). Once a cluster's values are in the site, its
git render holds example values, and a root on git would sync them: such a
cluster stays on its trusted artifacts, and is fixed by break-glass with
the site.

The git render of a cluster that promotes holds the two
policies of the check before the sync (the kyverno component renders them
wherever the cluster promotes, in both renders, since the components
artifact is the committed render), and both refuse every git source. So
before step 3, pause the `kyverno` `Application`'s automated sync and the
root's (The check before the sync, Lifting the webhook, step 1), and delete
the `ValidatingAdmissionPolicyBinding` `trusted-application-sources` and the
`ImageValidatingPolicy` `trusted-artifacts-attested`. Leave `kyverno` out
of the syncs in steps 4 and 5, and its automated sync off, until a commit
that stops the cluster promoting, one that drops `kargo` and `kyverno` from
its components, is on `main`; otherwise its sync would put both back and
refuse every `Application`. The committed render of the cluster is the git render,
with its git root, so the way back is to apply that root and let it walk the
waves, as the cutover did the other way. Every `Application` keeps its
name, so nothing is orphaned; guard the claims as the cutover does, since
the git root would prune them.

1. Freeze the `Stage` (Rollback, Freeze), so Kargo does not try to move a
   root that no longer syncs the artifact.
2. Let the platform `AppProject` allow git and `trusted` both, as the
   cutover's step 2 does, and mark the claims `Prune=false`, as its step 3.
   The patch holds only until the root syncs the git render's platform
   `AppProject`, which it applies at wave -1 and which allows git alone, so
   step 4 leaves it out.
3. Patch the root to the git root's source, `main` of the repository, with
   its automated sync and its ignores left out for now, and take the
   `Stage`'s annotation off:

   ```sh
   d=holos/deploy/clusters/$cluster/components
   kubectl -n argocd annotate application argocd-apps kargo.akuity.io/authorized-stage-
   kubectl -n argocd patch applications.argoproj.io argocd-apps --type merge -p '{
     "spec":{"source":{"repoURL":"https://github.com/holos-run/distro.git",
       "path":"'$d'/argocd-apps","targetRevision":"main","directory":null},
       "ignoreDifferences":null,"syncPolicy":{"automated":null}}}'
   ```

4. Sync the root without pruning, every `Application` and the claims'
   `AppProject`s but not the platform's, as the cutover's step 4 does. Each
   child moves back to its git directory, and each `project-<claim>`, once on git, takes its claim's
   `Application` and `AppProject` back by its self-heal. The root's git
   directory holds the root itself, so the sync puts back its automated
   sync and its tracking annotation.
5. Sync the root again, without pruning, whole, so the platform
   `AppProject` allows git alone. Remove the `Prune=false` marks, and check
   that every `Application` syncs `https://github.com/holos-run/distro.git`
   at `main`.

## Run on 2026-12-08, marina

What was run and what was only written:

| Section | State |
| --- | --- |
| Break-glass, with the worker stopped and started again | run, on the merge of this page (below) |
| Rollback, both ways | run, on a test `Project` (below) |
| Direct pin | run with the `kubectl` patch on a test `Application`; `argocd app set` not run |
| Bootstrap | written only: marina was not rebuilt. Step 2's listing was run against marina's render, step 5 is Break-glass without `--allow-no-floor`, and step 6 is `promotion-registry.md`'s copy, run before. Steps 1, 3, 4, 7, 8 and 9 were not run, and no root on an OCI source has been applied by bootstrap |
| Cutover from git | run on marina, steps 1 to 6 (The cutover, below) |
| Direct pin | run on marina's real root once, to the cutover's first artifact with the Kargo objects (The cutover, below) |
| Rollback, the freeze | run on the real `Project`: the patch held against self-heal (The cutover, below) |
| Back to git | written only |
| The check before the sync | run on marina, the lift and a break-glass promotion end to end (The check before the sync, below) |
| Cutover from git, on shipyard | run, steps 1 to 6, with `default` guarded and handed over (Run on 2026-12-09, shipyard, below) |
| Break-glass with `--allow-no-floor`, the first promotion of a cluster | run on shipyard, the worker stopped (Run on 2026-12-09, shipyard) |
| The cluster that runs the worker, the rollback | rehearsed on shipyard before its cutover, the worker, its hook and Kargo's controller stopped (Run on 2026-12-09, shipyard) |

A review after the run changed some commands: Break-glass's checkout of
`$rev`, Direct pin's own credential, the ProjectConfig patch and its
check, and Bootstrap's steps 2 to 4 and 8. Those that only read were run
against marina's render and marina: step 2's listing and its split of the
hooks, Direct pin's listing of `trusted`, the checks for an `Application`
that manages the root or a `ProjectConfig` (today's git root lists
itself, as the text says), and step 8's guard, with a candidate that had
no digest. The rest are written only.

Break-glass, on #352's merge, `1fbee595`, signed by GitHub's web-flow key:

- **The worker stopped.** At 15:04:16Z the automated sync of shipyard's
  `argocd-apps` and `render-worker` was removed and `render-worker-promote`
  scaled to 0. #352 was merged at 15:04:27Z. The hook signalled
  `promote-marina`, which started run `fea3c652-…` from the hook's pod and
  waited, with no worker, until 15:09:16Z.
- **Render.** From a fresh clone, with the `candidates+breakglass` robot
  read from marina: tag `00000845-20261208T150424Z-1fbee595b7d5`,
  components `sha256:fe6570cd…4545`, apps `sha256:dcb4adf3…1132`, in
  1 min 18 s.
- **Promote.** With the break-glass key and both break-glass robots, in
  33 s: all nine gates passed, `builder` `breakglass`, and `last` was
  `00000843` (`299f6ac8`), promoted by the worker. Each artifact in
  `trusted` has one attestation, whose `builder.id` is
  `https://holos.run/distro/promote/breakglass` and whose subject is the
  trusted digest.
- **The worker started again** at 15:06:56Z with a sync of the root, and was
  ready at 15:09:19Z. Run `fea3c652-…` then rendered `1fbee595` again, got
  the same two digests, and its promote answered `promoted: true,
  alreadyPromoted: true`, with `last` the same tag and builder
  `breakglass`. The run completed at 15:12:04Z. A poll's signal at
  15:10:01Z coalesced into it. `argocd-apps` and `render-worker` were
  `Synced` and `Healthy` with their automated policy back once the root's
  sync finished.
- The clone and the robots' configs were removed.

The rollback and the pin were run with a throwaway Kargo `Project`
`ap8-rollback`: a `Warehouse` on `trusted/apps`, its tags let in a few at a
time with `allowTagsRegexes`, and a `Stage` whose `argocd-update` moved a
test `Application`. The `Application` synced the apps artifact with a
`directory.include` that matched no file, under an `AppProject` that allowed
only `ConfigMap`s in a namespace of its own, so no real `Application` was
touched.

- **Freeze.** `00000837` and then `00000839` were auto-promoted. With
  `autoPromotionEnabled: false`, `00000837`'s `Freight` was promoted by
  hand, with no hold set, and the `Application` went back to its digest.
  `00000841` then arrived as `Freight`, and was not promoted in the
  minutes that followed. Turning auto-promotion on again promoted
  `00000841` as soon as the `Stage` was refreshed, and not before: the
  `Stage` reads the `ProjectConfig` when it reconciles.
- **Hold.** With auto-promotion on, `00000837` was promoted by hand: the
  `Promotion` carried `kargo.akuity.io/auto-promotion-hold:
  Warehouse/apps`, and the `Stage`'s holds named it. `00000843` arrived and
  was not promoted, a refresh of the `Stage` included. A `Promotion` of
  `00000843` by hand carried `kargo.akuity.io/auto-promotion-resume` and
  cleared the hold.
- **Pin.** Under the hold, the test `Application` was patched to
  `00000839`'s digest, and synced it. Kargo left it there; the `Stage`
  turned `Unhealthy`, naming the `Application`'s revision. Promoting the
  candidate moved it back.
- The `Project`, the `AppProject` and the `Application` were deleted.

### The cutover

marina moved from git to its trusted artifacts on 2026-12-08, from
16:01:53Z to 16:12:54Z, on `trusted` tag
`00000856-20261208T155353Z-6ec250266204` (main `6ec25026`): apps
`sha256:09b54ebf…385c`, components `sha256:4414419d…7006`.

- **Before.** 50 `Application`s in `argocd`, every one `Synced` and
  `Healthy` at `6ec25026` from `holos-run/distro.git`, managing 1,154
  objects between them; 6 `AppProject`s. The apps artifact held the same 49
  names but `argocd-apps`, each in `argocd` with the same project.
- **Step 2.** The root's comparison afterwards: 54 objects `OutOfSync`, 49
  `Application`s and 5 `AppProject`s, none with `requiresPruning`, and the
  root no longer among them.
- **Step 4.** 16:02:09Z to 16:08:00Z. Each child moved in its wave. As
  written there, each `project-<claim>` took its claim's objects back while
  it synced git, then held at `OutOfSync` once it synced the artifact,
  with `Prune=false` keeping them; handing each to the root by its tracking
  annotation let the sync go on. Nothing was pruned.
- **Step 5.** 16:08:05Z to 16:12:20Z: all 50 `Application`s `Synced` and
  `Healthy` on `oci://quay.$domain/trusted/`, the claims' `Application`s
  and `AppProject`s the root's, and the platform `AppProject` allowing only
  `trusted/components` and `trusted/apps`.
- **After.** The same 1,154 objects, each with the UID it had before: none
  deleted, none re-created. The root's count went from 47 to 54, each
  `project-<claim>`'s down by 2, its claim's `Application` and
  `AppProject`. The only object no `Application` lists now is the root
  itself, which no longer manages itself. The objects listed as needing a
  prune were the same four as before, Argo CD's own hook objects and a
  product's finished `Job`.
- **Step 6, Kargo.** #359, which renders the Kargo `Project`, merged at
  16:26:25Z. The hook started `promote-marina` run `f3fdaffe-…` at
  16:26:27Z, which promoted tag `00000860-20261208T162624Z-17d071f0307c`
  (apps `sha256:915c8b54…d190`, components `sha256:83712c49…897a`) by
  16:29:53Z. Kargo did not exist yet, so the root was pinned to it by
  hand (Direct pin's `kubectl` patch) at 16:29:58Z. Its sync made the
  `Project`, `Warehouse` and `Stage`; the `Warehouse` made `Freight`
  `21760eaa…` of that tag at 16:33:24Z, and the `Stage` promoted it at
  once, `marina.01m9b81cy0xz5qbmf50gsbqf4q.21760ea`, which waited for the
  pin's sync to end and then synced the root itself, `Succeeded` at
  16:37:15Z. The `Stage` was `Healthy` and `Verified`.
- **The freeze.** `autoPromotionEnabled` was turned off by hand at
  16:37:25Z. The `kargo` `Application` stayed `Synced` and `Healthy` and
  the patch held until it was turned on again at 16:47:33Z.

A Kargo promotion syncs the root, which walks every wave as the root's
sync always does, so a promotion takes about four minutes after its
`Freight` appears.


### The check before the sync

The two policies reached marina warning only, with #365 (`06436952`), and
were turned to `Deny` with #367 (`d5594f6f`). #365's own `Promotion` could
not be refused by what it delivered, and was admitted; so was #367's,
which the policies of #365 only warned on. After #367: the binding
`["Deny"]`, the webhook
`ivpol.validate.kyverno.svc-fail-finegrained-trusted-artifacts-attested`
`Fail` with the `matchCondition`, the `Stage`'s `argocd-update` at a 20
minute timeout, and all 52 `Application`s `Synced` and `Healthy`. Both
`Promotion`s errored at the old five minute timeout while their syncs went
on to succeed; a `Promotion` by hand of the same `Freight` then succeeded.

The tests, on 2026-12-08 from 21:25Z, numbered as in the brief of the
build item. Each test artifact was a copy of the apps manifest of
`00000878` with one annotation added, so a new digest with no referrer,
pushed with `trusted+breakglass` by `oras manifest push`. A user
`ap12-tester`, bound to a `Role` in `argocd` that may get, patch and update
`Application`s and nothing else, stood for a non-admin with edit rights.

1. **A normal promotion.** #368's merge, `70ae9820`, tag
   `00000880-20261208T224521Z-70ae9820b12f`, apps
   `sha256:4eb5a18d…09c9`: the `Stage` promoted its `Freight` at
   22:53:40Z, and the `Promotion` succeeded at 22:58:31Z, the root's sync
   having run 22:53:42Z to 22:58:30Z, 4 min 49 s, inside the new 20 minute
   timeout and close to the old five. Kyverno, at V(4), verified the apps
   digest once with the worker's key when Kargo changed the root, and the
   components digest, `sha256:7bfe8711…55eb`, 6 times across its three
   pods as the root's sync changed each child; the other 333 checks of the
   components digest in those five minutes logged `image attestation
   verification cache hit`. All 52 `Application`s were `Synced` and
   `Healthy` after.
2. **No attestation.** Tag `99999999-20991231T000000Z-000000000000` pushed
   at 21:25:54Z. The `Warehouse` made `Freight` `e2a63ad3…` of it and the
   `Stage` promoted it at 21:31:05Z: the `Promotion` `Errored` 4 s later at
   `argocd-update`, `met error threshold of 1`, with the webhook's message,
   `an OCI source in trusted has no SLSA v1 provenance attestation from a
   key in holos/attestation-keys`, naming the digest and each attestor's
   `no matching attestations`. The root kept `sha256:e348f90b…c108`. A
   patch of the root to the digest was refused as `ap12-tester` by the
   shape policy's identity rule, and as `kargo-controller` and as the
   admin by Kyverno, with the same message; a patch of `hello` to it as
   `ap12-tester` was refused by Kyverno.
3. **Another key.** A second digest, attested with
   `cosign attest --type slsaprovenance1` by a key made for the test, with
   the worker's own predicate for `marina` and `apps`: the same three
   patches of the root refused the same way, Kyverno's message adding
   `accepted signatures do not match threshold, Found: 0, Expected 1`.
4. **Another cluster.** A third digest, attested by the test key with the
   predicate's `cluster` set to `shipyard`. A copy of the policy that also
   trusts the test key, bound to a namespace of its own and to dry runs,
   refused an `Application` on it with `the attestation names another
   cluster or another artifact`, and admitted one on the second digest
   (the test key, `marina`) and one on `00000878`'s. The copy was deleted.
5. **The shape policy, Kyverno at zero.** With Kyverno scaled to zero and
   its webhook configurations gone, dry-run patches of `hello` were refused
   by `trusted-application-sources` for: the host in upper case,
   `quay.$domain:443`, another organization, a git source, a Helm OCI
   source (`chart` set, no `oci://`), a tag in place of a digest, an
   operation whose source differs from the spec's, an operation whose
   revision differs, an operation with `manifests`, a source hydrator, a
   Helm parameter on a platform `Application`, and another destination.
   The auto-sync form, an operation whose revision and source equal the
   spec's, was admitted. On the root: a spec change as Argo CD's server
   (the UI's and `argocd app set`'s identity) refused; as `kargo-controller`
   and the admin admitted; a sync operation with no spec change as Argo
   CD's server admitted.
6. **Auto-sync's form.** `hello`'s automated sync at 21:51:49Z wrote an
   operation whose `revision` was the spec's `targetRevision` and whose
   `source` was the spec's `source`, field for field.
7. **Self-heal.** With Kyverno's `Service` pointed at no pods, so that its
   webhook configuration stayed and every call failed, a deleted
   `ServiceAccount` of `hello` was put back by self-heal in 3 s, while a
   dry-run change of `hello`'s spec failed with `failed calling webhook
   ... no endpoints available`. With Quay scaled to zero (Kyverno up, the
   `quay` `Application`'s automated sync paused): spec changes were
   refused with `failed to get imagedata ... 503`, but the same deletion
   was not healed. Argo CD resolves each `Application`'s digest in Quay on
   every refresh, and all 52 read `Unknown` with a `ComparisonError` from
   the `HEAD` of the manifest. Quay was scaled back to one at 21:58:18Z,
   ready at 21:59:30Z, and `hello` healed at 22:00:23Z. So self-heal
   survives Kyverno being down, not Quay; that is Argo CD's OCI source, not
   the policies (When Kyverno or Quay is down, above).
8. **A claim's owner.** As Argo CD's server, the identity the UI writes
   with, `hello-app`'s `targetRevision` was set to an unattested digest in
   `trusted/components` (refused by Kyverno), to `00000876`'s components
   digest, attested by the worker (admitted), and back. The UI itself was
   not used.
9. **Break-glass.** #369's merge, `7977c2c5`, promoted with the worker
   stopped on shipyard (23:08:48Z to 23:13:34Z): render and promote by
   break-glass from 23:09:19Z to 23:11:05Z, tag
   `00000882-20261208T230856Z-7977c2c59b8f`, apps `sha256:611f6401…0067`,
   components `sha256:386a55ac…038f`, every gate passed, `builder`
   `breakglass`, `last` `00000880` by the worker; `cosign
   verify-attestation` with `breakglass.pub` passed. The worker, started
   again, found both attestations by the break-glass key and pushed no
   other. The `Warehouse` made `Freight` `8ab971b5…` at 23:13:55Z, and its
   `Promotion` passed both policies: Kargo moved the root, and the root's
   sync changed every child to the break-glass components digest. The sync
   ran from 23:15:06Z to 00:10:46Z, so the `Promotion` errored at 20
   minutes; one by hand of the same `Freight` succeeded at 00:14:36Z
   (Break-glass, step 5, says why the sync is slow). In three minutes of
   it, Kyverno logged 246 failed verifications of the components digest
   with the worker's key and 246 cache hits with the break-glass key.
   Kyverno was back at V(2), all 52 `Application`s `Synced` and `Healthy`.
10. **Direct pin.** At 22:14:02Z the admin's patch of the root to
    `00000876`'s apps digest, `sha256:b1e5de49…a93c`, attested by the
    worker, was admitted; its sync ran 22:14:29Z to 22:23:50Z, and put
    #365's warning-only policies back with it. A `Promotion` by hand of
    `00000878`'s `Freight` moved the root back (sync 22:24:28Z to
    22:33:10Z), `Deny` again; the `Promotion` errored at the five minute
    timeout of #365's `Stage`, and one more of the same `Freight`, under
    #367's 20 minutes, succeeded at 22:36:45Z. `argocd app set` was not
    run: the shape policy refuses its identity's change of the root's
    spec (test 5).
11. **The `matchCondition`.** In the webhook configuration after each start
    of Kyverno (21:35:50Z, 22:02:45Z): `request.operation == 'CREATE' ||
    object.spec != oldObject.spec`.
12. **Nothing else.** Kyverno's webhooks: `cel-exception`, `exception`,
    `global-context`, `policy-validating` and `policy-mutating` on Kyverno's
    own kinds, `Fail`; `verify-mutating` on Kyverno's own `Lease`s,
    `Ignore`; the resource webhook on `Application`s, `Fail`; the resource
    mutating configuration empty. With Kyverno unreachable (test 7), a
    `Deployment`, a `ConfigMap` and a `Lease` were created and updated, and
    a `Freight` annotated, and none was refused; an annotation of an
    `Application`, which changes no spec, was admitted too. With Kyverno
    scaled to zero there were no Kyverno webhook configurations at all:
    Kyverno deletes them as it stops when its `Deployment` asks for zero
    replicas, which this page's first draft did not say.
13. **The lift.** Step 1 at 21:33:27Z; step 2 at 21:33:33Z, the
    configurations gone with the pods; step 4 at 21:34:48Z, ready and the
    configuration back with its `matchCondition` at 21:35:50Z. Run again
    end to end at 22:01:45Z: a dry-run spec change of `hello` admitted
    while lifted, Kyverno back at 22:02:45Z, step 5 at 22:02:52Z, the root's
    sync done at 22:07:07Z with `argocd-apps`, `kyverno` and `quay`
    automated and all 52 `Synced` and `Healthy`. Step 5 first said the
    root's sync puts its own policy back; an OCI root does not manage
    itself, so it is patched back.
14. **Removing a key.** A copy of the policy without `worker.pub`, bound to
    dry runs of the root: a change of the root's `spec.info` was refused,
    the root being on a worker-attested digest, and an annotation was
    admitted. After test 9, with the root on the break-glass artifact, a
    copy without `breakglass.pub` refused the same change, which the real
    policy admitted. Each copy was deleted.
15. **The rogue tag.** At 22:08:25Z the `Stage` was frozen, and
    `00000878`'s `Freight` promoted by hand, with no hold. The test tags,
    `99999999-…` and two others in `trusted/apps` and one in
    `trusted/components`, were deleted with Quay's API (204 each), the
    rogue `Freight` deleted, and the `Stage` unfrozen at 22:13:22Z: the
    newest `Freight` was `00000878`'s again, no holds, `Healthy`.

16. **The contract and CI.** `go run ./cmd/contract-check holos/deploy`
    found no violation on any cluster after each change of the run, and
    the `Render` check passed on #365, #367, #368, #369 and the pull
    request that recorded this.

The `Role`, its binding and the test namespaces were deleted. Kyverno's
logging went back to the chart's V(2) with #369, which break-glass
promoted (test 9).

## Run on 2026-12-09, marina: the guard

The guard, the identity rule on every platform `Application`, the narrower
RBAC of Kyverno and Argo CD's server, and the `not-dry-run` condition,
tested before and after #371 merged. Every test ran as the admin, with
`--as` for another identity and `--dry-run=server` unless it says
otherwise.

1. **Before the merge, as warnings.** Copies of the new
   `trusted-application-sources` and of `kyverno-guard` were bound with
   `Warn` and `Audit` next to the live policies. Dry runs as Argo CD's
   server, Kargo's management controller, KRO, Kargo's controller and the
   application controller warned on every case below that is refused, and
   on no case that is admitted. The live policies admitted three of them
   then: the server scaling Kyverno to zero, Kargo's management controller
   setting Kyverno's `webhooks` selector to leave out `argocd`, and the
   server pointing the `kyverno` `Application` at #365's components digest.
2. **Two promotions with the copies bound.** Both `Promotion`s succeeded
   (01:05:24Z to 01:16:53Z and 01:17:05Z to 01:29:06Z), all 52
   `Application`s `Synced` and `Healthy`. In the API server's audit log
   from 00:00Z to 01:31Z, every one of the copies' 17 audit annotations
   came from the impersonated tests, and none from a real request: no
   controller, the application controller among them, wrote anything the
   new rules refuse, so the application controller left the root's
   writers. The copies were deleted before the merge.
3. **The rollout.** #371's `Freight`, `00000886`, promoted from 01:50:48Z
   to 01:57:18Z with no step by hand: Kargo's change of the root, then the
   application controller's sync, are the two writers the new rules keep.
4. **The cases, under `Deny`.** Refused, by `kyverno-guard`: the server
   scaling Kyverno to zero or deleting its `Deployment`, the `kyverno`
   `Application` or the `argocd` namespace, or patching `trusted-sync`;
   KRO deleting the `kyverno` namespace; Kargo's management controller
   patching Kyverno's `ConfigMap`; the application controller scaling
   Kyverno to zero, or updating `trusted-sync`. Refused by RBAC: the
   server patching the `ImageValidatingPolicy` or deleting the
   `Application` CRD. Refused by `trusted-application-sources`: the server
   pointing `kyverno` at #365's components digest, moving it out of
   `platform`, changing the root's spec, or adding Helm parameters to the
   claim `Application` `hello-app`; the application controller changing
   the root's spec; Kargo's controller changing `kyverno`'s spec.
   Admitted: the holos-controller's update of `trusted-sync`; the
   application controller's patch of Kyverno's `Deployment`, of the
   `ImageValidatingPolicy` and of `kyverno`'s spec; the admin scaling
   Kyverno to zero; the server patching another `Deployment`, syncing
   `kyverno`, and changing `hello-app`'s spec; Kargo's controller and the
   admin changing the root's spec (the direct pin's identity).
5. **RBAC.** `kubectl auth can-i` as Argo CD's server: no `delete` or
   `patch` of webhook configurations, `ValidatingAdmissionPolicy`s or
   their bindings, `ImageValidatingPolicy`s or CRDs; still `patch` of
   `Deployment`s and `Application`s, and `delete` of pods. As Kyverno: no
   `deletecollection` of `validatingwebhookconfigurations`, still
   `delete`.
6. **The `not-dry-run` condition.** With the admin, whom the shape policy
   admits, a change of `kyverno`'s digest to one that is not in Quay was
   admitted as a dry run and refused when written, by Kyverno, with
   `MANIFEST_UNKNOWN`. The API server's count of calls to the webhook
   grew by 2,087 over the two promotions of test 2, about 1,040 each,
   and by 594 from before #371's promotion to after it, whose sync ran
   partly under the old condition; with nothing promoting it grew by 7 in
   19 minutes.
7. **The lift**, as the admin: step 1 at 01:58:12Z; step 2's scale at
   01:58:17Z, the pods gone at 01:58:19Z, and 15 seconds later the
   configuration still there with `failurePolicy: Fail`, refusing a
   change of `kyverno`'s spec with "failed calling webhook" while an
   annotation was admitted. The configuration deleted at 01:58:34Z; then
   the server's scale back to three refused by the guard, and the
   admin's admitted at 01:58:35Z; Kyverno ready, its configuration back
   with `spec-changed` and `not-dry-run`, at 01:59:36Z. Step 5 at
   01:59:41Z; the root's sync done by 02:03:29Z, both `Application`s
   automated and all 52 `Synced` and `Healthy`.
8. **Who is left.** A `kubectl auth can-i` sweep of every
   ServiceAccount gave the list in `promotion-registry.md`, Not closed:
   the controllers that can act as the application controller or Kyverno,
   and the webhook configuration's other writers.
9. **Argo CD's local admin** was left enabled: `holos/README.md`'s login as
   `admin` and the bootstrap's port-forward use it.

## Run on 2026-12-09, shipyard

shipyard moved from git to its own trusted artifacts (Attested_Promotion,
move-shipyard-the-way-marina-moved), in the order marina took, with the
check before the sync warning only until a promotion had passed it.

- **Kyverno and Kargo.** #373 (`97b248e9`, 03:10:34Z) gave shipyard the two
  organizations with their robots and repositories, Kargo with the
  `Project` `seabank-promotion`, the `Warehouse` `apps` and the `Stage`
  `shipyard`, and Kyverno with the check, `Warn` and `Audit` alone
  (`promotion.enforce: false`). Its git root synced it by 03:18:11Z, all 49
  `Application`s `Synced` and `Healthy`. Kyverno and Kargo started after
  trust-manager wrote `private-ca` into their namespaces, so neither needed
  a restart. The `Stage` was frozen at 03:18:30Z, before anything was in
  `trusted`, so that it would not promote into a root that still synced
  git. The worker's three copies of shipyard's robots were made in
  `seabank-render` at 03:18:47Z, server-side, and checked current.
- **The worker.** #374 (`9d0f5b15`, 03:28:05Z) added shipyard to the
  worker's targets. The worker rolled at 03:29:05Z and made
  `poll-main-shipyard`, whose first poll started `promote-shipyard` run
  `48208833-…` at 03:30:02Z: its render `Job` pushed tag
  `00000893-20261209T032805Z-9d0f5b158e37` to shipyard's `candidates`
  through the ingress gateway, and `promote` refused it, `no floor`.
- **The first promotion, by break-glass.** The worker was stopped at
  03:33:05Z (Break-glass, step 1), and `00000893` rendered and promoted
  from a laptop with `--allow-no-floor`: apps `sha256:900878ce…d21b`,
  components `sha256:051bc677…135c`, every gate passed, the attestation's
  builder `breakglass`, naming `shipyard` and `apps`. Step 5, as now
  written, started the worker again from 03:35:51Z to 03:37:53Z, and a
  start by hand, run `ab9b8e6a-…`, answered `promoted: true,
  alreadyPromoted: true`, `last` the same tag by `breakglass`. The frozen
  `Warehouse` made `Freight` `7e534ac7…` of it.
- **The first promotion by the worker.** #375 (`cd1f8031`, 03:49:53Z): the
  hook started `promote-shipyard` run `f5eb8d43-…` at 03:49:55Z, which
  promoted `00000895-20261209T034952Z-cd1f803190d8` (apps
  `sha256:0e8214f6…768d`, components `sha256:1c81c36c…5b91`), builder
  `worker`, by 03:52:56Z. `Freight` `660e697c…`.
- **The rehearsal**, 03:57:47Z to 03:58:15Z, on a `Project`
  `ap13-rehearsal` whose `Stage` had auto-promoted both `Freight` into a
  test `Application` (The cluster that runs the worker, The rehearsal).
  The worker and the hook were scaled to zero with their automated syncs
  removed. Frozen at 03:57:51Z; a `Promotion` by hand of `7e534ac7…`
  `Succeeded` at 03:57:57Z, with no hold. Kargo's controller scaled to
  zero at 03:57:59Z; the `Application` pinned by hand to `00000895`'s
  digest at 03:58:04Z and back to `00000893`'s at 03:58:09Z, each synced.
  Kargo's controller back at 03:58:11Z, the `Stage` `Healthy` on
  `7e534ac7…`; unfrozen at 03:58:12Z, and `660e697c…` promoted by
  03:58:15Z. The root's sync put back the worker and the hook by
  04:01:15Z, all 50 `Application`s `Synced` and `Healthy`. The `Project`,
  the `Application`, its `AppProject` and namespace were deleted.
- **The cutover** (Cutover from git), on `00000895`. Step 1: the apps
  artifact held the same 48 names as the cluster but the root. Step 2 at
  04:02:11Z; the root's comparison: 48 `Application`s and 5 `AppProject`s
  `OutOfSync`, none with `requiresPruning`, the root not among them. Step 3
  at 04:02:12Z, and `default` marked at 04:02:45Z. Step 4 from 04:02:51Z to
  04:16:29Z: `argocd`, once on the artifact, listed `default` with
  `requiresPruning`, which the mark held, and the root waited on it until
  `default` was handed over at 04:13:11Z; `holos-run`, `previews` and
  `temporal-smoke` were handed over at 04:15:36Z, 04:15:47Z and
  04:16:08Z. Step 5 from 04:16:39Z to 04:19:57Z: the root `Synced` and
  `Healthy`, the platform `AppProject` allowing only `trusted`. Step 6 at
  04:20:02Z. Unfrozen at 04:20:45Z: the `Stage` promoted `660e697c…` into
  the root, which already ran it, `Succeeded` at 04:23:42Z.
- **Before and after.** Before: 49 `Application`s `Synced` and `Healthy`
  at `cd1f8031` from git, 1,144 objects listed. After: 49 on
  `oci://quay.$domain/trusted/`, the root on `trusted/apps` and 48 on
  `trusted/components`, 1,143 listed. 1,140 objects kept their UIDs. The
  other three were the `argocd` chart's `PreSync` hook objects
  `argocd-redis-secret-init` (`ServiceAccount`, `Role`, `RoleBinding`),
  which `BeforeHookCreation` re-creates at every sync of `argocd`, and
  which were listed for pruning before; the fourth difference is the
  root, which no longer lists itself. Nothing was pruned. The root lists
  53 objects, from 47: the claims' three `Application`s and three
  `AppProject`s and `default`; `argocd` one fewer, each `project-<claim>`
  two fewer.
- **Through the pipeline it runs.** #376 (`f8cd994f`, 04:32:36Z), which
  turned the check to `Deny`: the hook signalled `promote-marina` and
  `promote-shipyard` at 04:32:39Z, run `fed4e079-…` promoted
  `00000897-20261209T043236Z-f8cd994f4556` (apps `sha256:6772f4dc…d308`,
  components `sha256:a5eb8b13…9a08`) by 04:36:26Z, the `Warehouse` made
  `Freight` `90c0ce5f…` at 04:42:55Z, and its `Promotion`, admitted by the
  warning-only policies, `Succeeded` from 04:42:55Z to 04:46:18Z. Then both
  bindings read `[Deny]` and the webhook `Fail`, with the `spec-changed`
  and `not-dry-run` conditions.

The `Warehouse` made `Freight` between one and six and a half minutes
after the promote step tagged the artifact. Right after a push,
shipyard's Quay listed the tags of `trusted/apps` without the new one for
some minutes, while the tag itself resolved.

The check, under `Deny`, from 04:46:56Z. The test artifact was a copy of
`00000897`'s apps manifest with one annotation added, a new digest with no
referrer, pushed with `trusted+breakglass` as
`00000897-20261209T235959Z-ffffffffffff`, which sorts after `00000897` and
before the next merge's tag:

1. **Unattested, through Kargo.** The `Warehouse` made `Freight`
   `5357847c…` of it at 04:47:56Z; the `Stage` promoted it, and the
   `Promotion` `Errored` at 04:47:57Z at `argocd-update`, with Kyverno's
   message: no SLSA v1 provenance attestation from a key in
   `holos/attestation-keys`. The root kept `00000897`'s digest.
2. **Unattested, by hand.** A patch of the root to the digest was refused
   by Kyverno as the admin and as Kargo's controller, and by the shape
   policy's identity rule as Argo CD's server.
3. **The guard**, with `--dry-run=server`: Argo CD's server scaling Kyverno
   to zero, and deleting the `kyverno` `Application`, refused by
   `kyverno-guard`; the admin's scale to zero admitted. Argo CD's server
   changing `render-worker`'s spec refused by the identity rule; its sync
   of `render-worker` with no spec change admitted.
4. **The rogue tag** (Rollback, A rogue tag): the `Stage` was frozen at
   04:48:27Z, the tag deleted with Quay's API (204), and the `Freight`
   deleted. A first deletion of the `Freight` before the tag was gone
   would have let the `Warehouse` make it again: delete the tag first, as
   the steps say. `oras manifest delete` with `trusted+breakglass` is
   refused by Quay, which grants a robot no `delete` scope. Quay listed
   the deleted tag for under two minutes more; the `Stage` was unfrozen at
   04:50:11Z once it did not, with no `Freight` of the tag left. The
   `Stage` read `Unknown` health after the refused `Promotion`, until a
   `Promotion` by hand of `00000897`'s `Freight` `Succeeded` from
   04:50:24Z to 04:53:07Z (Rollback, step 3), as the rogue tag's step 1
   does before the deletion.

## Run on 2026-12-09, shipyard: the review's rehearsal

A read-only review of shipyard's cutover found the case of the cluster
that runs the worker weak and its rehearsal light. This run answered it,
on shipyard, with marina left promoting. Times are UTC.

| Time | Step | Result |
| --- | --- | --- |
| 05:45 | distro #378 merged: retired keys, the Deny floor, the rendertest over every promoting cluster, the promote worker's server names | promoted to both clusters; each `Warehouse` ignores the tags below its floor |
| after both `Stage`s took #378 | `Freight` below the floor deleted: two on shipyard (`00000893`, `00000895`), eight on marina (`00000860` to `00000876`) | none made again |
| 05:59 | distro #379 merged: the rehearsal's annotation on `render-worker-promote` and `kargo-controller` | promoted 06:06:38 to 06:10:35, Kargo's controller replaced during its own `Promotion`, which succeeded |
| 06:11:33 | worker and hook at zero, root and `render-worker` paused, `Stage` frozen | |
| 06:11:34 | `Promotion` by hand of `602e219c` (#378) | `Succeeded` 06:15:12; root `Synced`, `Stage` `Healthy`; `kargo-controller` back on its old `ReplicaSet` |
| 06:15:21 | `render-worker` synced by hand | worker and hook back on the old template; the pins that followed moved them with the root, self-heal on |
| 06:15:26 | `kargo` paused, `kargo-controller` at zero | |
| 06:18:41 | root pinned by `system:masters` to #379's digest | `Succeeded`, under `Deny` |
| 06:21:30 | | the pin back's sync put `kargo`'s automated policy back, and it started the controller |
| 06:22:10 | root pinned back to #378's digest | `Succeeded`; `Stage` `Healthy` on `602e219c` |
| 06:22:17 | unfrozen | `Stage` on `9f2a691d` (#379) at 06:25:50 |
| 06:25 to 06:28 | root's automated policy back, with a sync | 49/49 `Synced` and `Healthy`, both pods annotated again |
| 06:29:08 | Lifting the webhook, steps 1 and 2; `quay` paused | webhook configuration gone at 06:29:13, both bindings still `Deny` |
| 06:29:21 | `quay`'s committed render at `706a68e`, 41 files, applied with `--dry-run=server` and Argo CD's field manager; `trusted/apps` resolved | admitted; Quay answered |
| 06:30:18 | Kyverno at three | webhook back, `Fail`, `spec-changed` and `not-dry-run` |
| 06:33:04 | the pause lifted with the root's sync | root, `kyverno` and `quay` automated again |

The rehearsal rolled back to #378's `Freight`, the one before the change it
moved, rather than to `7a4f694`, so the `Warehouse`'s floor stayed in
place throughout.


## Run on 2026-12-17, marina and shipyard: the bootstrap with the site

A rehearsal, by dry run, of every apply of Bootstrap and of Bootstrap Argo
CD in `holos/README.md`, from the local render these steps make: the
distro at `aec659f2` (#478), and for marina the site's `main` head, which
listed marina with no value yet, so its render was byte for byte the
committed tree (`diff -r` printed nothing). Each apply ran as written, with
`--dry-run=server` added, against the running cluster with its admin
kubeconfig. Nothing was written to a cluster or a registry.

| Step | Command | marina, from `--site-dir` | shipyard, committed tree |
| --- | --- | --- | --- |
| Break-glass, step 2 | `promote check-source` with the site flags, then the site's list | 5 gates passed, `site-signed-commit` and `site-on-main` among them; `listed` true | the same 5 gates passed (check-source takes no cluster); `listed` false |
| Local render | `cmd/render --site-dir --out` | 1471 files, no example value left | none: `d` is `holos/deploy/clusters/shipyard/components` |
| Bootstrap Argo CD | `cilium`, `coredns`, `argocd` (namespace, then directory), `management-namespaces` | 28, 7, 1 and 55, 3 objects; admitted | the same counts; admitted |
| Bootstrap, step 2 | the listed components, namespaces then the rest, then hooks, with Bootstrap's opening `d`, which step 2 no longer resets | 34 components, from `cilium-resources` to `quay`, 645 objects, 4 of them the hooks of `rustfs`, `keycloak-realm` and `substrate`; admitted | 31 components, 643 objects, the same 4 hooks; admitted |
| Bootstrap, step 4 | `kargo` without its `Project`, `ProjectConfig`, `Warehouse` and `Stage` | 3 namespaces, 62 objects; admitted | the same; admitted |
| Bootstrap, step 8 | the platform `AppProject` and the root on the running root's digest, with the claims' ignores | admitted, under the shape policy, with 1 ignore | admitted, with 1 ignore |

A review found that Bootstrap, step 2's block, as first written, set `d`
again to the committed tree, so after the values move marina would have
applied example pools from step 2 on. The block now refuses an unset `d`
and keeps the opening block's; marina's step 2 rows were run again with it,
from a fresh render with the site, with the same 34 components and 645
objects.

Step 8's `AppProject` was the git render's, not the apps artifact's, which
the run did not pull. Break-glass's `cmd/render --cluster` and `cmd/promote`
were not run: the render pushes to `candidates`, and `promote` has no mode
that checks the gates without copying, beyond `check-source`. The rest of
the site's path through them was last run by the worker for the same
distro commit and site head, which promoted it.

`talosvm list -site-dir` read marina's VMs from the site; `create`,
`restart` and `resize` were not run, not even with `-dry-run`, and take
`-site-dir` as the steps pass it (`-h`).
