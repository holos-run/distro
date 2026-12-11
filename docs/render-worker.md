---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# The render worker

This runbook is for a platform owner. It says what the render worker on
shipyard runs, how to start a render and promotion of a cluster by hand, how
to read what it did, and what to do when a promotion is refused. It is part
of the Attested_Promotion planning project: the worker renders a target
cluster at a commit on `main` into two artifacts in the target's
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
of `holos/pins/shipyard.cue`. The source is
[`images/render-worker`](../images/render-worker). Its targets,
`RenderWorker.targets`, are marina and shipyard itself: the worker renders
and promotes the cluster it runs on, whose Kargo then promotes the worker
like every other component
([`bootstrap-and-break-glass.md`](bootstrap-and-break-glass.md), The
cluster that runs the worker).

| What | Name |
| --- | --- |
| Kubernetes namespace | `seabank-render`, restricted, outside the mesh, ingress denied |
| Temporal namespace | `seabank-render`, made by the temporal component's namespace Job (`Temporal.platform`) |
| Temporal client | the Keycloak Client `temporal-worker-seabank-render`, in the group `/platform/render/temporal/workers`, which holds `seabank-render:worker` and `seabank-render:write` |
| Token | the Secret `seabank-render-temporal-token`, keys `token` and `ca.crt`, refreshed every 5 minutes; the worker reads it again for every call |
| Workflow | `PromoteCluster`, ID `promote-<cluster>`, on the task queue `promote` |
| Promote worker | Deployment `render-worker-promote`, task queue `promote`: runs the workflow, every activity, and the `promote` built into the image |
| Render Job | one Job per render, `render-<cluster>-<commit>-<suffix>`, from the template in the ConfigMap `render-worker-job`: runs the commit's own `cmd/render` |
| Poll schedule | `poll-main-<cluster>`, one per target, made or updated by the promote worker when it starts: runs `PollMain` every 5 minutes |
| Push webhook | Deployment `render-hook` in the namespace `seabank-render-hook`, behind `render-worker.<domain>` on the ingress gateway: `render-worker hook` |
| Hook's Temporal client | the Keycloak Client `temporal-hook-seabank-render`, in the group `/platform/render/temporal/hook`, which holds `seabank-render:write` alone; its token is the Secret `seabank-render-hook-temporal-token` in `seabank-render-hook` |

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
anything else in `trusted`. It holds the Temporal token, `promote-worker-key`,
`<target>-candidates-promote` and `<target>-trusted-promote`, and its service
account may create, read and delete Jobs, and list pods, in `seabank-render`
alone.

The image carries the tools `holos/tools.sh` pins, installed by `tools.sh`
itself, and `cmd/render` checks them (`tools.sh check`). A commit that bumps
a tool fails its render until the image is published again with it
([`forks.md`](forks.md), Images) and the pin moves.

The worker needs no GitHub credential. It clones and fetches the public
distro anonymously, `promote`'s main-head gate reads `main` with `git
ls-remote`, and the pins gate reads the attestations of holos-run/controller
and holos-run/authenticator from GitHub's REST API without a token, 60 calls
an hour, one per distinct pinned image and digest, and verifies them offline
with `gh attestation verify --bundle` (`cmd/verify-pins`).

It trusts the targets' private roots, from `ClusterRoots`, beside the
system's and shipyard's own: Go reads every file in `SSL_CERT_DIR`.

A site's overlay is not read: `promote` refuses a candidate rendered with a
site directory, so the worker holds no overlay credential. When it does, the
render Job's clone fetches the site's repository beside the distro's, with a
read credential mounted beside the tokens.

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
  API. A render Job reaches GitHub, Go's module proxy and checksum
  database, `storage.googleapis.com`, where the proxy redirects the download
  of some module zips, and each target's Quay: shipyard's own through the
  ingress gateway, by its TLS server name alone, since Cilium sends a
  connection to the gateway's load balancer address from inside the cluster
  to the gateway's pods, which a rule on a name does not match
  (`promotion-registry.md`, Reaching shipyard's own Quay, names the gap
  this leaves). `storage.googleapis.com` serves every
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

`PromoteCluster` takes a cluster and a commit. For each commit it runs:

1. `Render`: fetch `main` and run `promote check-source --source <source>
   --revision <commit>`. A refusal is `SourceRefused`, naming the gates, and
   no Job starts. Then start a render Job for the cluster and the commit,
   wait for it, read its pod's termination message, and delete it. Its
   result is `cmd/render`'s JSON: the commit, the tag, the manifest's
   digests and the two candidates' digests.
2. `Promote`: fetch `main` and run `promote --candidate - --key cosign.key
   --source <source> --registry <the target's Quay> --main origin/main
   --candidates-registry-config ... --trusted-registry-config ...
   --invocation promote-<cluster>/<run id>`, with the key's password in
   `COSIGN_PASSWORD`. The source and the registry are the worker's
   (`RENDER_WORKER_REGISTRIES`), never the candidate's. Its result is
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

It ends when no request is left. It completes if the last commit was
promoted or already promoted, and fails if the last commit was refused,
naming the gates (`Refused`), or failed before `promote` decided (`Failed`).
Its result, or the failure's details, lists every commit it tried.

### Retries

| Step | Timeout | Retries | Not retried |
| --- | --- | --- | --- |
| `ResolveMain`, `Newest` | 1 minute | 5 attempts, from 10 s, doubling | |
| `Render` | 45 minutes, heartbeat 2 minutes; the Job's own deadline is 40 minutes | 3 attempts, from 30 s, doubling | `SourceRefused` (check-source refused the commit), `UnknownCluster` (no token or registry for the cluster), `BadCandidate` (output that is not `cmd/render`'s, or of another commit) |
| `Promote` | 20 minutes, heartbeat 2 minutes | 3 attempts, from 30 s, doubling, when `promote` printed no result, or passed every gate and failed in the copy (`CopyFailed`) | the same; and a refusal, which is a result |

A refusal by the `main-head` gate alone means `main` moved between the fetch
and `ls-remote`; the activity fetches again and runs check-source or
`promote` once more, up to three times. Any other refusal is final for that
run. A copy that failed is safe to run again: `promote` copies by digest,
pushes no second attestation, and tags last.

### What goes into the history

Only commits, digests, tags and gate results: the request, `cmd/render`'s
JSON, `promote`'s JSON and the summary. No rendered file and no overlay
value: every client of the namespace, and the platform's owners with
Temporal's system read role, can read the history. A failure carries only
the last line of what failed, cut to 512 bytes; the whole of a render's
output is in its pod's log while the Job lasts, an hour at most after it
ends if the worker could not delete it.

## What starts it

Three things ask for a render, all with signal-with-start of
`promote-<cluster>`, so each joins a run that is going and starts one that is
not: a push to `main` through GitHub's webhook, the poll schedule as the
webhook's fallback, and a start by hand, below.

### The push webhook

holos-run/distro has a webhook for push events, JSON, with SSL verification
and a secret. GitHub sends it to a public name outside the distro, which a
proxy at the site forwards to `render-worker.<domain>` on shipyard's ingress
gateway, from GitHub's hook ranges (the `hooks` of
`https://api.github.com/meta`) and the site's own network alone. The
gateway sends it to the `render-hook` Service, and a NetworkPolicy lets
only the gateway reach the pod.

`render-worker hook`:

- answers 401 unless `X-Hub-Signature-256` is the HMAC-SHA256 of the body
  under the secret, read from the Secret `render-hook-github` for every
  request;
- answers 409 to an `X-GitHub-Delivery` it already handled, a redelivery
  among them. It remembers them in memory for 72 hours, so a restart
  forgets them; it runs one replica. A delivery whose signal failed (502)
  is forgotten, so GitHub's redelivery tries it again;
- answers 200 `pong` to a ping and 200 `ignored` to every other event, a
  push to another branch, a tag, another repository's push and the
  deletion of `main`;
- answers 200 `ignored` to a push to `main` whose `ref` and `after` it
  already acted on under another delivery ID, or whose `after` is the head
  it last asked for;
- answers 202 to a push to `main` once it signalled each target, which
  `RENDER_HOOK_CLUSTERS` lists (`RenderWorker.targets`).

It asks for `main`'s head, an empty commit, never for the payload's
`after`, which it uses only to log and to drop a repeat. The workflow resolves `main` with `git
ls-remote` when it gets to the request, a request for `main`'s head wins its
coalescing, and `promote` checks whatever commit it renders. So a payload
cannot steer a render to any commit but `main`'s head.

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

The secret is made by hand, never in git. To rotate it, make a new one,
replace the Secret with `kubectl create secret generic render-hook-github
--from-file=secret=<file> --dry-run=client -o yaml | kubectl replace -f -`,
and set the same value on the webhook with `gh api -X PATCH
repos/holos-run/distro/hooks/<id>/config -f secret=...`. The hook reads the
Secret again for every request; the kubelet updates the mounted file within
a minute or two, and deliveries refused meanwhile can be redelivered.

### The poll schedule

When it starts, the promote worker creates, or updates, a schedule per
target, `poll-main-<cluster>`, every `RENDER_WORKER_POLL_INTERVAL` (5
minutes by default), with overlapping polls skipped. Each poll runs
`PollMain` on the `promote` queue: `ResolveMain`, then `LastRendered`, which
describes the latest run of `promote-<cluster>` and reads, from a closed
run's result or its failure's details, the commit it tried last. It signals
for `main`'s head (`SignalPromote`) when no run is kept, when a run is
running, which coalesces as any request does, or when `main`'s head is not
the commit the closed run tried last. So a missed delivery is picked up
within one interval, an idle cluster starts no render Job, and a head that
was refused or failed is not tried again every interval: a new commit on
`main` or a start by hand tries again.

To pause it, `temporal schedule toggle --pause -s poll-main-<cluster>` with
the admin tools, below; the worker leaves a schedule's paused state alone
when it updates it.

## Starting it by hand

The worker's own identity starts the workflow: exec its client in the
promote worker. As a platform owner:

```sh
export KUBECONFIG=$HOME/.config/holos/talos/shipyard/kubeconfig
commit=$(git ls-remote https://github.com/holos-run/distro refs/heads/main | cut -f1)
kubectl -n seabank-render exec deploy/render-worker-promote -- \
  render-worker start --cluster marina --commit $commit --wait
```

It prints `workflow promote-marina, run <run id>` to stderr, then the
summary as JSON, and exits 1 if the last commit was refused or failed.
Without `--wait` it returns once the request is in. Without `--commit` it
renders `main`'s head. A start while the cluster's workflow runs joins it,
and `--wait` then waits for that run.

So the exit status and the run's state speak for the run, not for your
commit. If a poll's or a hook's signal joins the run after your commit is
refused at a gate, the run goes on to their commit, and can end `Completed`
with exit status 0 while your commit was refused. The refusal then shows
only in the summary's `attempts[]`: read the entry whose `commit` is yours,
its `promoted`, `failedGates` and `error`, and do not take exit 0 as a
promotion:

```sh
kubectl -n seabank-render exec deploy/render-worker-promote -- \
  render-worker start --cluster marina --commit $commit --wait |
  jq --arg c $commit '.attempts[] | select(.commit == $c)'
```

The commit must be a full hash on `main`'s first-parent line: a merge or a
direct push that was `main`'s head.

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
| `committed-render` | A file of the candidates is not the committed render of the cluster at the commit: the render lied, or the committed `holos/deploy/` is not what the CUE renders. Find out which before anything else; the detail names the files. |
| `signed-commit`, `on-main` | The commit is not one Argo CD would sync. Promote a later commit on `main`. |
| `newer-than-last-promoted` | The commit is not newer than what `trusted` holds. Promote a later commit. With no floor, after a key is removed rather than retired, a platform owner promotes by hand with `--allow-no-floor` (`promotion-registry.md`). |
| `trusted-tag` | The tag in `trusted` names other artifacts. A tag is never moved: find out why before anything else. |
| `pins` | A pin is not an attested release. Fix the pin on `main` and promote the fix. |
| `attestation` | The worker's key is not the committed `worker.pub`. Rotate as `promotion-registry.md` says. |

`SourceRefused` comes before any render: the commit is not signed by a key
in `signing-keys/` at `main`, is not on `main`'s first-parent line, or
`main`'s head is not signed. Promote a later commit on `main`.

A failure before `promote` decided, such as a render that refused the tools,
names the error. The render Job's pod log has the rest while the Job lasts:
`kubectl -n seabank-render logs job/<name>`. For a tool bump, publish the image with the new tools and
move `pins.renderWorker` first.

## Upgrading the worker

Bump `images/render-worker/VERSION`, merge, dispatch Publish images with
`render_worker_version`, and set `pins.renderWorker` in
`holos/pins/shipyard.cue` to the version and the digest the run's summary
lists. A workflow that runs during the rollout replays on the new worker; a
change to the workflow's code that is not deterministic for a run in flight
needs the run to finish first.

The new worker updates each `poll-main-<cluster>` schedule when it starts,
to its interval and action, so a change to either reaches the schedule with
the rollout. A target removed from `RenderWorker.targets` keeps its schedule
until it is deleted by hand with `temporal schedule delete -s
poll-main-<cluster>`: until then its polls go on asking for renders of the
cluster, which fail with `UnknownCluster`. The hook is the same image, so it rolls out with the
worker.
