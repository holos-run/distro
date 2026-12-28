---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# The render worker

This runbook is for a platform owner. It says what the render worker on
shipyard runs, how to start a render and promotion of a cluster by hand, how
to read what it did, and what to do when a promotion is refused. It is part
of the Attested_Promotion planning project: the worker renders a target
cluster at a commit on `main`, or, for a cluster that renders with a site
directory, at the commit on `main` the site pins, into two artifacts in the target's
`candidates` organization (`cmd/render --cluster`), and promotes them, with
their attestations, to `trusted` (`cmd/promote`).
[`promotion-registry.md`](promotion-registry.md) says what the two
organizations hold and how the worker's tokens and key are made.
[`bootstrap-and-break-glass.md`](bootstrap-and-break-glass.md) says what to
do when the worker is down: render and promote by hand with the break-glass
key, pin Argo CD by hand, roll back, and bootstrap a rebuilt cluster.

## What runs

The `render-worker` component renders it on shipyard
(`holos/components/render-worker.cue`, `RenderWorker`), from the image
`ghcr.io/holos-run/render-worker` pinned by digest in `pins.renderWorker`
of shipyard's pins. The garage's site directory holds them, `cue/pins/shipyard.cue`,
as it holds all of shipyard ([A cluster the site
owns](sites.md#a-cluster-the-site-owns)). The source is
[`images/render-worker`](../images/render-worker). Its targets,
`renderWorkers.shipyard.targets` in the site's `cue/render-worker.cue` and
`RenderWorker.targets` in the worker's own render, are marina, treasury, ate1
and shipyard itself: the worker renders and promotes the cluster it runs on, whose Kargo then
promotes the worker like every other component
([`bootstrap-and-break-glass.md`](bootstrap-and-break-glass.md), The
cluster that runs the worker).

| What | Name |
| --- | --- |
| Kubernetes namespace | `seabank-render`, restricted, outside the mesh, ingress denied |
| Temporal namespace | `seabank-render`, made by the temporal component's namespace Job (`Temporal.platform`) |
| Temporal client | the Keycloak Client `temporal-worker-seabank-render`, in the group `/platform/render/temporal/workers`, which holds `seabank-render:worker` and `seabank-render:write` |
| Token | the Secret `seabank-render-temporal-token`, keys `token` and `ca.crt`, refreshed every 5 minutes; the worker reads it again for every call |
| GitHub token | the Secret `render-worker-github`, key `token`: an hour's token of the GitHub App `holos-render-worker`, which may read attestations alone, minted every 30 minutes; the worker reads it again for every promotion |
| Workflow | `PromoteCluster`, ID `promote-<cluster>`, on the task queue `promote` |
| Promote worker | Deployment `render-worker-promote`, task queue `promote`: runs the workflow, every activity, and the `promote` built into the image |
| Render Job | one Job per render, `render-<cluster>-<commit>-<suffix>`, from the template in the ConfigMap `render-worker-job`: runs the commit's own `cmd/render` |
| Poll schedule | `poll-main-<cluster>`, one per target, made or updated by the promote worker when it starts: runs `PollMain` every 5 minutes |
| Push webhook | Deployment `render-hook` in the namespace `seabank-render-hook`, behind `render-worker.<domain>` on the ingress gateway: `render-worker hook` |
| Hook's Temporal client | the Keycloak Client `temporal-hook-seabank-render`, in the group `/platform/render/temporal/hook`, which holds `seabank-render:write` alone; its token is the Secret `seabank-render-hook-temporal-token` in `seabank-render-hook` |
| Site | `RenderWorker.sites`: marina, shipyard, treasury and ate1 render with the garage's site directory, `ssh://git@github.com/holos-run/garage-site.git` ([The site](#the-site)) |
| Site's read credential | the Secret `garage-site-read` in `seabank-render`, of type `kubernetes.io/ssh-auth`, key `ssh-privatekey`: a read-only deploy key of holos-run/garage-site alone, made by hand |
| Site's webhook secret | the Secret `render-hook-site` in `seabank-render-hook`, key `secret`, made by hand |

Only a render Job runs the code of a commit, and only after the promote
worker ran `promote check-source` on the commit: `main`'s head is the
source's now and signed, and the commit is signed by a key `main` commits and
is on `main`'s first-parent line. The Job's pod clones the distro into a new,
empty workspace, keeps Go's caches there, runs `go run ./cmd/render` in a
process group it kills when it ends, writes `cmd/render`'s output to its
termination message, and is deleted with its Job. So nothing a commit's code
leaves behind outlives its render. The pod holds `<target>-candidates-render`
and nothing else: no Temporal token, no Kubernetes API token, no key.

The promote worker never runs code from a commit. It runs the image's
`promote`, which reads the commit's files from git objects and checks every
file of both candidates against the committed render of the cluster at the
commit (the `committed-render` gate), so a render that lied cannot put
anything else in `trusted`. A markdown file of the tree, such as the
`README.md` of a cluster whose committed tree holds example values, is
compared byte for byte as a file of the components artifact without being
read as YAML: Argo CD reads no markdown. It holds the Temporal token, `promote-worker-key`,
`<target>-candidates-promote` and `<target>-trusted-promote`, and its service
account may create, read and delete Jobs, and list pods, in `seabank-render`
alone.

The image carries the tools `holos/tools.sh` pins, installed by `tools.sh`
itself, and `cmd/render` checks them (`tools.sh check`). A commit that bumps
a tool fails its render until the image is published again with it
([`forks.md`](forks.md), Images) and the pin moves.

The worker needs no GitHub credential for the distro. It clones and fetches
the public distro anonymously, `promote`'s main-head gate reads `main` with `git
ls-remote`, and the pins gate reads the attestations of holos-run/controller
and holos-run/authenticator from GitHub's REST API, one call per distinct
pinned image and digest, and verifies them offline with `gh attestation verify
--bundle` (`cmd/verify-pins`).

Those calls carry a GitHub token for its rate limit alone. Without one GitHub
takes 60 calls an hour from the cluster's address, and one push to `main`
costs 20 to 25. The token is of the GitHub App `holos-render-worker`
(`RenderWorker.promote.github`), which may read attestations and nothing else.
A `GithubAccessToken` generator in the platform's management namespace mints
it for every repository of the organization, so that an image published from
another one needs no change here, every 30 minutes from the App's Secret, and a
scoped store copies it into `seabank-render` every 5. The App's private key
never leaves the management namespace, and a render Job gets neither the key
nor the token. With no token, or one GitHub refuses, the gate reads without
one, and the worker's log says so.

It trusts the targets' private roots, from `ClusterRoots`, beside the
system's and shipyard's own: Go reads every file in `SSL_CERT_DIR`.

### Making the GitHub App's Secret

An owner of the holos-run organization makes the App, once, with one
repository permission, Attestations read-only, and no webhook, generates a
private key, and installs it on all of the organization's repositories. The
Secret is made by hand, and does not go into git:

```sh
KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig \
  kubectl -n seabank-prj-platform create secret generic render-worker-github-app \
  --from-literal=appId=<app id> --from-literal=installationId=<installation id> \
  --from-file=privateKey=<dir>/holos-render-worker.pem
```

The installation's ID is in `gh api orgs/holos-run/installations`. Make the
Secret before the component is synced: without it the token's ExternalSecret
is not Ready, which holds up shipyard's promotion, though the worker runs.

### The site

A target in `RenderWorker.sites` (`renderWorkers`, whose shape is in
`holos/render-targets.cue`) renders with a
site directory ([`sites.md`](sites.md)), a private repository: marina, shipyard,
treasury and ate1, with the garage's, holos-run/garage-site. Its render is
of a pair, a site commit and the distro commit that site commit pins in its
file `distro.commit` ([The distro commit a site
pins](sites.md#the-distro-commit-a-site-pins)). A push to the distro alone
renders nothing for such a target: it takes a distro commit when the site
moves its pin. Its tag, its candidate
and its attestation name both (`cmd/render`, Two artifacts; `cmd/promote`,
The attestation). The site owns all four, so promote compares each render with the
site's own committed one ([A cluster the site
owns](sites.md#a-cluster-the-site-owns)). For a cluster of the distro whose values
alone are the site's, the committed render holds example values, and promote's
`committed-render` gate checks what stands in place of each.

The worker takes `RenderWorker.sites` from its own configuration, the
environment of its Deployment, never from the commit it renders. A change
to the list therefore takes effect only once shipyard has promoted it and
the worker has restarted with it: the render of the commit that adds a
target is still a render without the site. So a cluster joins in steps. The
site sets the cluster's values first, equal to the module's, then the
module adds the cluster here, and only after the cluster has run a render
with the site does the module make its values example defaults. A default
before then would give a render without the site example addresses, which
pass every gate and break the cluster.

- **The credential.** git reads the site over ssh with a read-only deploy
  key of holos-run/garage-site alone, the Secret `garage-site-read`, and
  checks GitHub's host key against the keys `RenderWorker.site` pins, which
  the ConfigMap `render-worker-known-hosts` holds, as
  `https://api.github.com/meta` lists them. Both pods reach `github.com` on
  22 for it ([Isolation and its limits](#isolation-and-its-limits)).
- **The render Job.** An init container, `site`, runs `render-worker
  clone-site`: it clones the site, whole, since the tag counts its commits,
  into a volume of its own and checks out the site commit. It is the only
  container that mounts the key. ssh needs a key file of its own user's,
  so it copies the key into its own `/tmp`, an in-memory volume that only
  it mounts, never the render's, and removes the copy when it is done. So
  the code of the distro commit, in the render's container, never holds
  the key. That container then runs `cmd/render --cluster <cluster>
  --site-dir <the clone>`. A render of a target with no site has neither the
  init container nor the key's volume.
- **The promote worker** keeps a full clone of the site beside the distro's,
  fetched before each step, and reads `main`'s head of the site with `git
  ls-remote`. It reads the key for each step that reads the site, so it
  starts, and serves every target with no site, before a platform owner
  made the key; until then a site target's steps fail and name the missing
  credential. `check-source` checks the site commit and its pin before any
  render, and `promote` checks them again with the render
  (`site-signed-commit`, `site-on-main`, `site-pin`), with `--site-source` and `--site` from the worker's
  configuration, never the candidate's.
- **What promote checks.** The site commit is signed by a key in
  `holos/signing-keys/` at the distro's `main`, the keys a distro commit is
  checked with, GitHub's web-flow key among them, so a merge in GitHub's UI
  of the site passes; it is on the first-parent line of the site's `main`;
  and its `distro.commit` names the pair's distro commit, and no other. The
  `committed-render` gate checks the render against the committed
  render at the distro commit, which holds the module's example values: a
  file may differ only where the committed file holds an example value, each
  example value stands for one value in every file of both artifacts, and
  each value in its place is of the example's kind and one the site's files
  give as a value at the site commit: a string of `network.json` or of the
  cluster's own `clusters/<cluster>/*.json`, or a string literal of
  `cue/**/*.cue` but `cue/components/`, never a key, a comment or prose; an
  IPv4 address may also be in one of their ranges, or in one of their CIDRs
  but for its network and broadcast addresses. Two example values may not
  stand for one value, and a YAML file must decode to the same data with the
  same scalar types (`cmd/promote/substitute.go`). The render may add files
  only for a component of the site's own ([A site's own
  component](sites.md#a-sites-own-component)): one the site commit lists in
  `site: components`, with its directory `cue/components/<name>/`, where the
  commit lists the cluster in `site: clusters`. Its files go below
  `components/<name>/` of the components artifact, and are exactly the
  files the site commit holds for it in
  `deploy/clusters/<cluster>/components/<name>/`, byte for byte, none more
  and none fewer; the fork commit's `holos/registry.cue` must mark the name
  `siteOnly`, and its committed render hold no file of that name. Its
  Application, `application-<name>.yaml` beside the root Application's, must
  be the committed Applications' template with the component's name,
  directory and the sync wave the registry keeps for it, syncing that
  directory of the components artifact at its digest
  (`cmd/promote/sitecomponents.go`). Nothing else may be added. A render with
  the site refuses a cluster that takes a `siteOnly` component the site does
  not list, so a fork that drops a component before the site adds it stops
  the cluster's renders rather than pruning it. A cluster that the site
  commit lists in `site: owns` is checked against that commit's own render
  and pins instead, with no value replaced ([A cluster the site
  owns](sites.md#a-cluster-the-site-owns)). The floor orders the pair: the
  distro commit descends from the floor's, and the site commit from the
  floor's site commit. A render with no site cannot follow one with it.
- **No site value in a public place.** The worker sets no commit status and
  writes no comment anywhere. A site render's digests and tags, which a
  per-file sha256 could be searched against the public example render with,
  go only into the cluster's Quay, the attestation and the workflow's
  history, which are private. A gate's detail names files, lines and counts,
  never a value.

#### Making the site's credentials

A platform owner makes the deploy key and the site's webhook secret by hand,
once, and neither goes into git. The deploy key, read-only, of the site's
repository alone, in a directory of your own outside any checkout:

```sh
ssh-keygen -t ed25519 -N '' -C render-worker -f <dir>/garage-site-read
gh repo deploy-key add <dir>/garage-site-read.pub -R holos-run/garage-site --title render-worker
KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig \
  kubectl -n seabank-render create secret generic garage-site-read \
  --type=kubernetes.io/ssh-auth --from-file=ssh-privatekey=<dir>/garage-site-read
rm <dir>/garage-site-read
```

`gh repo deploy-key add` makes a read-only key unless given
`--allow-write`; do not give it. The promote worker and each render Job
read the key whenever they read the site, so a rotation needs no restart
once the kubelet has updated the mounted Secret.

The site's webhook, with a secret of its own, to the URL the distro's
webhook sends to (`gh api repos/holos-run/distro/hooks --jq
'.[].config.url'`):

```sh
openssl rand -hex 32 > <dir>/render-hook-site
KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig \
  kubectl -n seabank-render-hook create secret generic render-hook-site \
  --from-file=secret=<dir>/render-hook-site
gh api -X POST repos/holos-run/garage-site/hooks -f name=web -F active=true \
  -f 'events[]=push' -f 'config[url]=<the distro webhook URL>' \
  -f 'config[content_type]=json' -f 'config[insecure_ssl]=0' \
  -f "config[secret]=$(cat <dir>/render-hook-site)"
rm <dir>/render-hook-site
```

GitHub's ping then answers `pong`. The hook reads the secret for every
request, so it needs no restart. To check the poll alone, disable the
webhook (`gh api -X PATCH repos/holos-run/garage-site/hooks/<id> -F
active=false`) and push to the site: the next `poll-main-marina` signals.

### Identities

The Temporal identity is the promote worker's alone. A render Job's pod has
no token for Temporal, so the code of a commit cannot poll the `promote`
queue, signal or start `promote-<cluster>`, or read the namespace's
histories. The Job pattern was chosen over a second Temporal namespace for
the render, with a client of its own: Temporal runs an activity only in its
workflow's namespace, so a second namespace needed a workflow of its own and
a client on the promote side to start it, and a long-lived render worker
would still have kept a workspace between renders.

### Isolation and its limits

- **Network.** Ingress to every pod in `seabank-render` is denied. Egress is
  allowed by a `CiliumNetworkPolicy` per pod (`RenderWorker.egress`): DNS to
  CoreDNS, through Cilium's DNS proxy, then by name on 443 alone. The promote
  worker reaches GitHub, its API, `ghcr.io` and the hosts verify-pins reads
  attestations and Sigstore's TUF roots from, each target's Quay, the ingress
  gateway (Temporal's frontend, at `temporal-grpc.<domain>`, and
  shipyard's own Quay, by those TLS server names alone) and the Kubernetes
  API. With a site, both pods also reach `github.com` on 22, for git over
  ssh with the site's deploy key. A render Job reaches GitHub, Go's module
  proxy and checksum database, `storage.googleapis.com`, where the proxy redirects the download
  of some module zips, and each target's Quay: shipyard's own through the
  ingress gateway, by its TLS server name alone, since Cilium sends a
  connection to the gateway's load balancer address from inside the cluster
  to the gateway's pods, which a rule on a name does not match
  (`promotion-registry.md`, Reaching shipyard's own Quay, names the gap
  this leaves). With a site, a render Job also reaches `quay.io` and the hosts
  it sends a download on to, `cdn01.quay.io` to `cdn06.quay.io`, for the CUE
  modules that a site pins ([The CUE modules a site
  pins](sites.md#the-cue-modules-a-site-pins)). Quay.io itself, and not a mirror
  of our own, since `cmd/render` verifies the signature of each module: a mirror
  would add a copy to keep and no safety. When Quay.io is down, a cluster of a
  site with pins is not rendered, and keeps what it runs. `storage.googleapis.com` serves every
  Cloud Storage bucket, so it widens what a render could fetch, and a lying
  render could send data out through a signed upload URL. A render holds no
  credential worth sending: the candidates robot can only push candidates,
  which promote checks.
- **Nodes.** A render Job's pod is never scheduled on the promote worker's
  node, and the promote worker never on a render's: required pod
  anti-affinity both ways.
- **No sandbox.** shipyard has no RuntimeClass: the `microvm` nodes carry
  gVisor and Kata extensions, but no RuntimeClass names them, and they are
  tainted for Atespaces. A render runs under the default runtime, restricted
  Pod Security (non-root, no capabilities, `RuntimeDefault` seccomp, a
  read-only root file system), and shares its node's kernel with whatever
  else runs there. A kernel exploit in a commit's code could reach that
  node's other pods; anti-affinity keeps the key off it, but not other
  workloads. A commit must be signed by a key in `signing-keys/` and on
  `main` before its code runs, which bounds who can try.
- **The Job API.** The promote worker's service account can make a Job that
  mounts any Secret in `seabank-render`, the key included, which it holds
  already. Nothing else holds that right.

## The workflow

`PromoteCluster` takes a cluster and a commit, and for a target with a site
a site commit too. For each commit, or pair, it runs:

1. `Render`: fetch `main` and run `promote check-source --source <source>
   --revision <commit>`, and for a target with a site, fetch the site's
   `main` and add `--site-source <site> --site <clone> --site-revision <site
   commit>`. A refusal is `SourceRefused`, naming the gates, and no Job
   starts. Then start a render Job for the cluster and the commit, with the
   site commit, wait for it, read its pod's termination message, the site
   container's if that failed, and delete it. Its result is `cmd/render`'s
   JSON: the commit, the site commit, the tag, the manifest's digests and
   the two candidates' digests.
2. `Promote`: fetch `main` and run `promote --candidate - --key cosign.key
   --source <source> --registry <the target's Quay> --main origin/main
   --candidates-registry-config ... --trusted-registry-config ...
   --invocation promote-<cluster>/<run id>`, with the key's password in
   `COSIGN_PASSWORD`, and for a target with a site `--site-source <site>
   --site <clone> --site-main origin/main`. The source, the site and the
   registry are the worker's (`RENDER_WORKER_REGISTRIES`,
   `RENDER_WORKER_SITES`), never the candidate's. Its result is
   `promote`'s JSON, `gates[]`, `promoted`, `alreadyPromoted` and `last`,
   whether it promoted or refused.

One workflow per cluster, `promote-<cluster>`, so one render of a cluster
runs at a time, which the floor needs: two promotions at once could both pass
it. A request while the workflow runs is a signal, and coalesces: when the
current commit is done, the workflow renders one commit for everything
requested meanwhile. A request for `main`'s head wins, read with `git
ls-remote` when the workflow gets to it. Otherwise the newest of the
requested commits on `main`'s first-parent line wins (the `Newest`
activity), so an older commit requested later never replaces a newer one.
A request for the commit it just rendered is dropped. After 20 commits in
one run it continues as new.

For a target with a site, each request is of a pair, a site commit and the
distro commit it pins. A request for the heads, from the hook, the poll or a
start with no commit, is for the site's `main`'s head and its pin, both read
when the workflow gets to it (`ResolveHeads` fetches that one commit and reads
its `distro.commit`), and wins the coalescing as a request for `main`'s head
does. Otherwise the newest of the requested site commits on the site's
`main`'s first-parent line wins (`NewestHeads`). A request that names a distro
commit alone is refused, before anything renders, where the site's head pins
another. A pair that resolves to the pair it just rendered is dropped. A push
to the site that leaves the pin alone renders the same distro commit with the
new site commit, and a push to the distro renders nothing.

A request for the heads waits 20 seconds (`settleWait` in
`images/render-worker/workflow.go`) before the workflow reads them, and takes
in every request that arrives meanwhile, so two pushes a few seconds apart are
one render. When one change spans the distro and a site, merge the distro's
half first, which renders nothing for a cluster of the site, and then the
site's half, with its pin at that merge: each cluster then renders and
promotes both commits once. Every promotion pays the wait, but for a start
that names a commit, which does not wait.

A push to a site rarely changes every cluster of it. So for a request for the
heads the workflow first runs `Unchanged`: check-source, as `Render` runs it,
and then `promote unchanged --cluster <cluster> --site-revision <site commit>`,
which compares the cluster's committed render and its pins, `deploy/clusters/`
and `cue/pins/` in the site, at the site's head and at the site commit that the
last promotion's signed attestation names. If git holds the same objects for
both, nothing is rendered or promoted, the attempt says `unchanged`, and the
cluster keeps the artifact it runs, under its older tag. A site that doesn't own
the cluster at both commits, or a last promotion that names no site commit, is a
change. So is a commit that changes the site's source, `cue/` or `distro.commit`,
and nothing in `deploy/`: its render may be forgotten, and the promotion then
refuses it. A commit that renders some clusters again and forgets this one is not
seen here, and the cluster stays at what it runs. The site's own check of its
render has to stop that, on its pull requests and on its `main`. An answer that fails is no answer, and the cluster is rendered. A
request that names a commit always renders, so a start by hand with both commits
is the way to render an unchanged cluster again.

It ends when no request is left. It completes if the last commit was
promoted, already promoted or unchanged, and fails if the last commit was refused,
naming the gates (`Refused`), or failed before `promote` decided (`Failed`).
Its result, or the failure's details, lists every commit it tried.

### Retries

| Step | Timeout | Retries | Not retried |
| --- | --- | --- | --- |
| `ResolveMain`, `ResolveHeads` | 1 minute | 5 attempts, from 10 s, doubling | `BadCandidate` (a site commit with no pin, or not the pin asked for) |
| `Newest`, `NewestHeads` | 20 minutes, heartbeat 2 minutes | 5 attempts, from 10 s, doubling | |
| `Unchanged` | 20 minutes, heartbeat 2 minutes | 2 attempts, from 5 s; then the cluster is rendered | `SourceRefused`, `UnknownCluster`, `BadCandidate` |
| `Render` | 45 minutes, heartbeat 2 minutes; the Job's own deadline is 40 minutes | 3 attempts, from 30 s, doubling | `SourceRefused` (check-source refused the commit), `UnknownCluster` (no token or registry for the cluster), `BadCandidate` (output that is not `cmd/render`'s, or of another commit) |
| `Promote` | 20 minutes, heartbeat 2 minutes | 3 attempts, from 30 s, doubling, when `promote` printed no result, or passed every gate and failed in the copy (`CopyFailed`), or when GitHub's rate limit is all that refused it (`RateLimited`), from when the limit resets | the same; and any other refusal, which is a result |

`Newest`, `Unchanged`, check-source and `promote` use the worker's one clone, so they run
one at a time, for all clusters. A step heartbeats while it waits for its
turn, and its timeout covers the wait and the work. A step that is cancelled
or timed out while it waits leaves the queue.

A refusal by the `main-head` gate alone means `main` moved between the fetch
and `ls-remote`; the activity fetches again and runs check-source or
`promote` once more, up to three times.

A refusal by the `pins` gate alone, where GitHub's rate limit is all that
failed, says nothing about the pins. `promote`'s result names the time the
limit resets, `retryAt`, and the next attempt runs just after it, at most 65
minutes later. The cluster's workflow waits meanwhile, and a commit requested
in that time is rendered after it. If the third attempt is refused too, the
run fails with `RateLimited`.

Any other refusal is final for that run. A copy that failed is safe to run again: `promote` copies by digest,
pushes no second attestation, and tags last.

### What goes into the history

Only commits, digests, tags and gate results: the request, `cmd/render`'s
JSON, `promote`'s JSON and the summary, which name the site commit beside
the distro's. No rendered file and no site value: every client of the
namespace, and the platform's owners with Temporal's system read role, can
read the history. The `committed-render` gate's detail on a site render
counts the example values the site replaced and names none. A failure carries only
the last line of what failed, cut to 512 bytes; the whole of a render's
output is in its pod's log while the Job lasts, an hour at most after it
ends if the worker could not delete it.

## What starts it

Three things ask for a render, all with signal-with-start of
`promote-<cluster>`, so each joins a run that is going and starts one that is
not: a push to `main` of the distro or of a site through GitHub's webhook,
the poll schedule as the webhook's fallback, and a start by hand, below.

### The push webhook

holos-run/distro has a webhook for push events, JSON, with SSL verification
and a secret. GitHub sends it to a public name outside the distro, which a
proxy at the site forwards to `render-worker.<domain>` on shipyard's ingress
gateway, from GitHub's hook ranges (the `hooks` of
`https://api.github.com/meta`) and the site's own network alone. The
gateway sends it to the `render-hook` Service, and a NetworkPolicy lets
only the gateway reach the pod.

holos-run/garage-site has a webhook of its own, for push events, JSON, with
SSL verification, to the same public name, and with a secret of its own, the
Secret `render-hook-site` (`RenderWorker.hook.sites`).

`render-worker hook`:

- answers 401 unless `X-Hub-Signature-256` is the HMAC-SHA256 of the body
  under one of the secrets, the distro's, read from the Secret
  `render-hook-github`, or the site's, read from `render-hook-site`, each
  read for every request. The secret that signed the body names the
  repository the delivery is for, and the payload's `repository.full_name`
  must name it too, or the push is ignored, so the site's secret cannot
  start a render as the distro, or the distro's as the site. A site's secret
  that cannot be read leaves the distro's pushes working: such a delivery is
  answered 500;
- answers 409 to an `X-GitHub-Delivery` it already handled, a redelivery
  among them. It remembers them in memory for 72 hours, so a restart
  forgets them; it runs one replica. A delivery whose signal failed (502)
  is forgotten, so GitHub's redelivery tries it again;
- answers 200 `pong` to a ping and 200 `ignored` to every other event, a
  push to another branch, a tag, another repository's push and the
  deletion of `main`;
- answers 200 `ignored` to a push to `main` whose repository, `ref` and
  `after` it already acted on under another delivery ID, or whose `after` is
  the head it last asked for of that repository;
- answers 202 to a push to the site's `main` once it signalled each target
  that renders with the site (`RENDER_HOOK_SITES`), and to a push to the
  distro's `main` once it signalled each target that renders with no site, the
  rest of `RENDER_HOOK_CLUSTERS` (`RenderWorker.targets`). With no such
  target, as today, it answers a push to the distro 200 `ignored`.

It asks for the heads, an empty commit, never for the payload's `after`,
which it uses only to log and to drop a repeat. It reads nothing else of a
payload: no commit message goes anywhere. The workflow resolves `main`, or the
site's `main` and its pin, when it gets to the request, a request for the heads
wins its coalescing, and `promote` checks whatever commit it renders. So a
payload cannot steer a render to any commit but the head, or the head's pin.

Its namespace holds only the hook, its webhook secret and its Temporal
token, apart from the worker's key and robots. Its Temporal client is its
own, with `seabank-render:write`, the least role upstream's authorizer lets
signal-with-start. Upstream's write includes everything `worker` may do,
polling the `promote` queue and completing its tasks among them, and
cancel, terminate, reset and schedule changes besides. So the distro's
Temporal server denies a client whose ID, the token's `azp`, begins
`temporal-hook-` every call but the health checks and
`SignalWithStartWorkflowExecution` (`images/temporal-server/authorizer.go`;
[holos/README.md](../holos/README.md), Temporal). A stolen hook token can
ask for a render of `main`'s head, or signal-with-start another workflow
ID in `seabank-render`, which runs only what the worker's image registered;
it cannot read a history, poll, complete a task, or end or change a
workflow or a schedule.

Its egress is DNS and the ingress gateway on 443 with the TLS server name
of Temporal's frontend, `temporal-grpc.<domain>`, which Cilium's proxy
checks in the ClientHello: the gateway's other names, Keycloak's among
them, are refused. Its request handling is bounded: at most four requests
are read at once (503 past that), a body is at most 5 MB (413), and each
request's signals have 20 seconds of their own, which GitHub's hang-up
after 10 seconds does not cut short. A signed push is remembered by its ref
and `after` as well as its delivery ID, and a push whose `after` is the head
it last asked for starts nothing, so a body replayed under a fresh delivery
ID is ignored.

The secrets are made by hand, never in git. To rotate the distro's, make a
new one, replace the Secret with `kubectl create secret generic
render-hook-github --from-file=secret=<file> --dry-run=client -o yaml |
kubectl replace -f -`, and set the same value on the webhook with `gh api -X
PATCH repos/holos-run/distro/hooks/<id>/config -f secret=...`; the site's
the same way, with `render-hook-site` and
`repos/holos-run/garage-site/hooks/<id>/config`. The two must differ. The hook reads the
Secret again for every request; the kubelet updates the mounted file within
a minute or two, and deliveries refused meanwhile can be redelivered.

### The poll schedule

When it starts, the promote worker creates, or updates, a schedule per
target, `poll-main-<cluster>`, every `RENDER_WORKER_POLL_INTERVAL` (5
minutes by default), with overlapping polls skipped. Each poll runs
`PollMain` on the `promote` queue: `ResolveHeads`, `main`'s head or, for a
target with a site, the site's `main`'s head and its pin, then `LastRendered`,
which
describes the latest run of `promote-<cluster>` and reads, from a closed
run's result or its failure's details, the commit, and the site commit, it
tried last. It signals for the heads (`SignalPromote`) when no run is kept,
when a run is running, which coalesces as any request does, or when the
heads are not the pair the closed run tried last, so a push to the site
with its webhook disabled is rendered within one interval too. So a missed delivery is picked up
within one interval, an idle cluster starts no render Job, and a head that
was refused or failed is not tried again every interval: a new commit on that
`main` or a start by hand tries again.

To pause it, `temporal schedule toggle --pause -s poll-main-<cluster>` with
the admin tools, below; the worker leaves a schedule's paused state alone
when it updates it.

## Starting it by hand

The worker's own identity starts the workflow: exec its client in the
promote worker. As a platform owner:

```sh
export KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig
kubectl -n seabank-render exec deploy/render-worker-promote -- \
  render-worker start --cluster marina --wait
```

It prints `workflow promote-marina, run <run id>` to stderr, then the
summary as JSON, and exits 1 if the last commit was refused or failed.
Without `--wait` it returns once the request is in. For a target with a site
it renders the site's head and the distro commit that head pins, and
`--site-commit <sha>` names another commit of the site, rendered with the
distro commit that one pins. For a target with no site it renders `main`'s
head, and `--commit <sha>` names another commit of the distro. `--commit` for a
target with a site only says which pin you expect: with any other it is
refused. A start while the cluster's workflow runs joins it, and `--wait` then
waits for that run.

So the exit status and the run's state speak for the run, not for your
commit. If a poll's or a hook's signal joins the run after your commit is
refused at a gate, the run goes on to their commit, and can end `Completed`
with exit status 0 while your commit was refused. The refusal then shows
only in the summary's `attempts[]`: read the entry whose `site`, or `commit`
for a target with no site, is yours, its `promoted`, `failedGates` and
`error`, and do not take exit 0 as a promotion:

```sh
site_commit=$(gh api repos/holos-run/garage-site/commits/main --jq .sha)
kubectl -n seabank-render exec deploy/render-worker-promote -- \
  render-worker start --cluster marina --site-commit $site_commit --wait |
  jq --arg s $site_commit '.attempts[] | select(.site == $s)'
```

A commit must be a full hash on the first-parent line of its repository's
`main`: a merge or a direct push that was `main`'s head.

## Reading what it did

In the UI, as a platform owner, open the namespace `seabank-render`
(`https://temporal.<domain>/namespaces/seabank-render/workflows`): the
owners' `temporal-system:read` reads every namespace. Or with the admin
tools, which reach the internal frontend:

```sh
kubectl -n temporal exec deploy/temporal-admintools -- \
  temporal workflow show --address temporal-internal-frontend:7236 \
  -n seabank-render -w promote-marina --output json
```

The `ActivityTaskCompleted` event of each `Promote` holds `gates[]`; a
refused gate has `"passed": false` and its `detail`. The
`WorkflowExecutionFailed` event names the gates in its message, such as
`promotion of <commit> to marina refused by gates: signed-commit`.

What started a run is in its first events: the identity of
`WorkflowExecutionStarted` and of each `WorkflowExecutionSignaled` is the
hook's pod (`render-hook-...`) for a push, the promote worker's for a poll,
and the promote worker's for a start by hand, which execs its client. The
hook's log names each delivery it acted on, refused or ignored:
`kubectl -n seabank-render-hook logs deploy/render-hook`. Each poll is a run
of `PollMain` named `poll-main-<cluster>-<time>`, whose result says main's
head, the state it read and whether it signalled; the schedule itself,
with its next run, is `temporal schedule describe -s poll-main-<cluster>`
with the admin tools as above.

To check an artifact in `trusted`, see [`promotion-registry.md`](promotion-registry.md),
The promote step and its keys.

## A refused promotion

A refused promotion copies nothing. Start it again by hand, with the same
commit, once its cause is fixed: the workflow ID is free again when the run
has closed, whatever its end. What fixes each gate:

| Gate | What to do |
| --- | --- |
| `main-head` | `main` moved, or its head is not signed by a key in `holos/signing-keys/`. Start again; for an unsigned head, push a signed commit. |
| `candidate` | The registry does not hold what the render reported, or the candidate names another source or registry. Start again, which renders again. |
| `committed-render` | A file of the candidates is not the committed render of the cluster at the commit: the render lied, or the committed `holos/deploy/` is not what the CUE renders. Find out which before anything else; the detail names the files. For a site render, a file may differ only at the committed file's example values, by values the site's files hold: a site value written in another form, such as base64 or a hash of it, or a site value missing from `network.json`, `clusters/` and `cue/`, is refused, and the detail names the file and the line, or counts the values, never one. |
| `signed-commit`, `on-main` | The commit is not one Argo CD would sync. Promote a later commit on `main`. |
| `site-signed-commit`, `site-on-main` | The site commit is not signed by a key in `holos/signing-keys/` at the distro's `main`, or is not on the first-parent line of the site's `main`. Push a signed commit to the site's `main`. |
| `site-pin` | The site commit's `distro.commit` is missing, is not one full hash on a line of its own, or names another distro commit than the pair's. Correct the file on the site's `main`. |
| `newer-than-last-promoted` | The commit, or the site commit, is not newer than what `trusted` holds, or a render with no site follows one with a site. A site's pin that goes back is refused here: to undo a distro change, revert it on the distro's `main` and pin the revert. Promote a later commit. With no floor, after a key is removed rather than retired, a platform owner promotes by hand with `--allow-no-floor` (`promotion-registry.md`). |
| `trusted-tag` | The tag in `trusted` names other artifacts. A tag is never moved: find out why before anything else. |
| `pins` | A pin is not an attested release. Fix the pin on `main` and promote the fix. A run that failed with `RateLimited` met GitHub's rate limit three times, and no pin is wrong: start it again after the time it names. |
| `attestation` | The worker's key is not the committed `worker.pub`. Rotate as `promotion-registry.md` says. |

`SourceRefused` comes before any render: the commit is not signed by a key
in `signing-keys/` at `main`, is not on `main`'s first-parent line, or
`main`'s head is not signed; or the site commit is not signed by such a key
or not on the site's `main`'s first-parent line, or does not pin the pair's
distro commit. Promote a later commit on `main`, or a site commit with a good
pin.

A failure before `promote` decided, such as a render that refused the tools,
names the error. The render Job's pod log has the rest while the Job lasts:
`kubectl -n seabank-render logs job/<name>`. For a tool bump, publish the image with the new tools and
move `pins.renderWorker` first.

### A module that a site pins is refused

A render Job that stops at `holos module check` names the problem in its error,
such as `packages.example.com/note@v0.2.0: no signature`. Nothing was rendered,
and the cluster keeps what it runs.

| The error says | What to do |
| --- | --- |
| `holos.sum is not what holos module check writes` | The site changed a version and not `holos.sum`. Run `holos module check` in the site's `cue/`, render again and commit both. |
| `the registry has the digest ...`, `the content ...` or, in the pod log, `has changed content` | The module changed under the same version. Do not write `holos.sum` again: ask who releases the module first. |
| `no signature`, `does not trust` | The release is not signed, or by a key that the site's `holos.keys` does not have. |
| `two major versions` | Two pins, or a pin and what a module asks for, are of one package. Keep one. |
| `cue vet failed`, and the pod log has `cannot find package` | A module that the site pins imports another that it does not pin. Run `cue mod get` for that one, then `holos module check`. |
| `could not get it` | The registry did not answer. The workflow tries three times. Then start it by hand. |

## Upgrading the worker

Bump `images/render-worker/VERSION`, merge, dispatch Publish images with
`render_worker_version`, and set `pins.renderWorker` in
`cue/pins/shipyard.cue` of the garage's site directory to the version and the
digest the run's summary lists. That merge deploys the new worker.

A new version of a tool in `holos/tools.sh` goes in this order, since an image
renders only the distro commits with its own tools: merge the tool's change here,
publish the image from that merge, pin the image in the site with the distro
commit as it was, wait until the new worker runs, and then move the site's
`distro.commit`. Between the last two steps a render of the older distro commit
fails, and each cluster keeps what it runs. 0.7.0 is the first image with a `holos`
that has `holos module check`, which a site that pins modules needs.

A workflow that runs during the rollout replays on the new worker; a
change to the workflow's code that is not deterministic for a run in flight
needs the run to finish first.

`RenderWorker.readsSites` holds the site's wiring, the render Job's site
container, the key, the host keys and the egress on 22, back until
`pins.renderWorker` is 0.4.0 or later, the first image that reads a site, so
a merge of the CUE before the pin moves changes nothing on shipyard. The
workflow marks its site code with a version (`site-heads`), so a run that
started on an older worker replays on the code it ran. The wait before the
heads are read has a version of its own (`settle-heads`), and so has the order
of a site's requests by its commits (`site-pins-commit`) and the question
whether a cluster changed (`skip-unchanged`, since 0.6.0), for the same reason.

An image before 0.5.0 knows no pin: it renders the site's head with the
distro's `main`'s head, and its `promote` has no `site-pin` gate. So the change
to 0.5.0 took two steps. The old worker promoted the commit that pinned the new
one, which was `main`'s head and which the site did not yet pin, and the site
then moved its pin to that commit or a later one: with an older pin the new
worker's pair is behind the floor, and is refused. The same holds in a rollback
to an older image, which renders `main`'s head again.

The new worker updates each `poll-main-<cluster>` schedule when it starts,
to its interval and action, so a change to either reaches the schedule with
the rollout. A target removed from `RenderWorker.targets` keeps its schedule
until it is deleted by hand with `temporal schedule delete -s
poll-main-<cluster>`: until then its polls go on asking for renders of the
cluster, which fail with `UnknownCluster`. The hook is the same image, so it rolls out with the
worker.
