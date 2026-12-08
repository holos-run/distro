---
# A maintainer page: kept off holos.run (tools/site-content).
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

## What runs

The `render-worker` component renders it on shipyard
(`holos/components/render-worker.cue`, `RenderWorker`), from the image
`ghcr.io/holos-run/render-worker` pinned by digest in `pins.renderWorker`
of `holos/pins/shipyard.cue`. The source is
[`images/render-worker`](../images/render-worker).

| What | Name |
| --- | --- |
| Kubernetes namespace | `seabank-render`, restricted, outside the mesh, ingress denied |
| Temporal namespace | `seabank-render`, made by the temporal component's namespace Job (`Temporal.platform`) |
| Temporal client | the Keycloak Client `temporal-worker-seabank-render`, in the group `/platform/render/temporal/workers`, which holds `seabank-render:worker` and `seabank-render:write` |
| Token | the Secret `seabank-render-temporal-token`, keys `token` and `ca.crt`, refreshed every 5 minutes; the worker reads it again for every call |
| Workflow | `PromoteCluster`, ID `promote-<cluster>`, on the task queue `promote` |
| Render worker | Deployment `render-worker-render`, task queue `render`: runs the commit's own `cmd/render` |
| Promote worker | Deployment `render-worker-promote`, task queue `promote`: runs the workflow, and the `promote` built into the image |

The two Deployments keep the code of a commit away from the key. The render
worker checks out the commit, after checking it is on `main`'s first-parent
line, and runs its `cmd/render` with `go run`, so the render is a function of
the commit; it holds only `<target>-candidates-render`. The promote worker
never runs code from a commit: it runs the image's `promote`, which reads the
commit's files from git objects, and holds `promote-worker-key`,
`<target>-candidates-promote` and `<target>-trusted-promote`.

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
render activity's checkout fetches the site's repository beside the
distro's, with a read credential mounted beside the tokens.

## The workflow

`PromoteCluster` takes a cluster and a commit. For each commit it runs:

1. `Render`, on the `render` queue: fetch `main`, refuse a commit that is not
   on its first-parent line (`NotOnMain`), check out the commit clean, run
   `go run ./cmd/render --cluster <c> --registry-config <candidates-render>`.
   Its result is `cmd/render`'s JSON: the commit, the tag, the manifest's
   digests and the two candidates' digests.
2. `Promote`, on the `promote` queue: fetch `main` and run `promote
   --candidate - --key cosign.key --main origin/main
   --candidates-registry-config ... --trusted-registry-config ...
   --invocation promote-<cluster>/<run id>`, with the key's password in
   `COSIGN_PASSWORD`. Its result is `promote`'s JSON, `gates[]`, `promoted`,
   `alreadyPromoted` and `last`, whether it promoted or refused.

One workflow per cluster, `promote-<cluster>`, so one render of a cluster
runs at a time, which the floor needs: two promotions at once could both pass
it. A request while the workflow runs is a signal, and coalesces: when the
current commit is done, the workflow renders the newest commit requested
meanwhile, once, and drops a request for the commit it just rendered. A
request with no commit means `main`'s head when the workflow gets to it,
read with `git ls-remote`. After 20 commits in one run it continues as new.

It ends when no request is left. It completes if the last commit was
promoted or already promoted, and fails if the last commit was refused,
naming the gates (`Refused`), or failed before `promote` decided (`Failed`).
Its result, or the failure's details, lists every commit it tried.

### Retries

| Step | Timeout | Retries | Not retried |
| --- | --- | --- | --- |
| `ResolveMain` | 1 minute | 5 attempts, from 10 s, doubling | |
| `Render` | 45 minutes, heartbeat 2 minutes | 3 attempts, from 30 s, doubling | `NotOnMain`, `UnknownCluster` (no token for the cluster), `BadCandidate` (output that is not `cmd/render`'s) |
| `Promote` | 20 minutes, heartbeat 2 minutes | 3 attempts, from 30 s, doubling, when `promote` printed no result | the same; and a refusal, which is a result |

A refusal by the `main-head` gate alone means `main` moved between the fetch
and `promote`'s `ls-remote`; the activity fetches again and runs `promote`
once more, up to three times. Any other refusal is final for that run.

### What goes into the history

Only commits, digests, tags and gate results: the request, `cmd/render`'s
JSON, `promote`'s JSON and the summary. No rendered file and no overlay
value: every client of the namespace, and the platform's owners with
Temporal's system read role, can read the history.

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

To check an artifact in `trusted`, see [`promotion-registry.md`](promotion-registry.md),
The promote step and its keys.

## A refused promotion

A refused promotion copies nothing. Start it again by hand, with the same
commit, once its cause is fixed: the workflow ID is free again when the run
has closed, whatever its end. What fixes each gate:

| Gate | What to do |
| --- | --- |
| `main-head` | `main` moved, or its head is not signed by a key in `holos/signing-keys/`. Start again; for an unsigned head, push a signed commit. |
| `candidate` | The registry does not hold what the render reported. Start again, which renders again. |
| `signed-commit`, `on-main` | The commit is not one Argo CD would sync. Promote a later commit on `main`. |
| `newer-than-last-promoted` | The commit is not newer than what `trusted` holds. Promote a later commit. With no floor, after a key rotation, a platform owner promotes by hand with `--allow-no-floor` (`promotion-registry.md`). |
| `trusted-tag` | The tag in `trusted` names other artifacts. A tag is never moved: find out why before anything else. |
| `pins` | A pin is not an attested release. Fix the pin on `main` and promote the fix. |
| `attestation` | The worker's key is not the committed `worker.pub`. Rotate as `promotion-registry.md` says. |

A failure before `promote` decided, such as a render that refused the tools,
names the error. For a tool bump, publish the image with the new tools and
move `pins.renderWorker` first.

## Upgrading the worker

Bump `images/render-worker/VERSION`, merge, dispatch Publish images with
`render_worker_version`, and set `pins.renderWorker` in
`holos/pins/shipyard.cue` to the version and the digest the run's summary
lists. A workflow that runs during the rollout replays on the new worker; a
change to the workflow's code that is not deterministic for a run in flight
needs the run to finish first.
