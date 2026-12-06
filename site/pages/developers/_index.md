---
title: "Developers"
description: >
  Start with a coding agent, llms.txt and AGENTS.md, or the CLI quick start.
  Then see the Onyx preview a developer made with one fly launch on a Holos
  cluster.
---

Holos is a Kubernetes platform written in CUE. You can try it today on your
own machine, with no account with us and no access from us. This page says where to
start, who can use a cluster with preview environments today, and what a
preview looks like.

## Start with your coding agent

The fastest way in is to let a coding agent, such as Claude Code, read the
project for you. Give it two things:

- [`https://holos.run/llms.txt`](/llms.txt), the index of every page on this
  site, each in Markdown.
- [`AGENTS.md`](https://github.com/holos-run/distro/blob/main/AGENTS.md) in
  holos-run/distro, written for the agent you ask. It says what Holos is and
  how mature, in facts the agent can check in the repository.

Then ask it how to get started. `AGENTS.md` routes you up a ladder of three
rungs. Each is a choice to go further.

| Rung | What you get | What it takes |
| --- | --- | --- |
| 1. Look | Clone, render, read the manifests. Change something and see the diff. | Linux, or macOS on arm64. About a minute. No cluster. |
| 2. Build | `tidepool`, a Holos cluster on your own Linux machine, with your workload behind sign-in. | Linux only, with 16 GB of memory, 6 CPUs and rootful Docker. About 25 to 45 minutes. A GitHub fork to deploy your own workload. |
| 3. Run it for real | Talos on Proxmox, as the project's own clusters run it. | Real hardware. A cloud has not been built yet. |

You can read the same ladder yourself: [the onboarding ladder](/docs/agents/)
and the [getting-started guide](/docs/getting-started/), which has every
command.

## Learn Holos by hand

Holos is a command line tool. The tutorial takes about an hour. Each step
shows the command to type and what it prints, so you can check your own
output against it.

{{< youtube PSdceGlhHGo >}}

The video was recorded with an earlier API version. The ideas still hold, and
the tutorial below uses the current API.

Follow the tutorials in this order:

1. [Overview]({{< relref "/docs/tutorial/overview" >}}): what Holos is and how
   it turns CUE into plain manifests.
2. [Setup]({{< relref "/docs/tutorial/setup" >}}): install `holos` and check its
   dependencies.
3. [Hello Holos]({{< relref "/docs/tutorial/hello-holos" >}}): make your first
   platform and render its first component.
4. [Helm values]({{< relref "/docs/tutorial/helm-values" >}}): give values to
   several Helm charts from one place.
5. [Kustomize]({{< relref "/docs/tutorial/kustomize" >}}): change what a chart
   renders without forking it.
6. [CUE]({{< relref "/docs/tutorial/cue" >}}): render a component directly from
   CUE.
7. [Validators]({{< relref "/docs/tutorial/validators" >}}): check rendered
   manifests against policy.

## The Holos CLI

The `holos` command renders a platform from CUE into plain manifests. The
current API is v1beta1. To learn it on its own, follow the
[CLI tutorial]({{< relref "/docs/tutorial/overview" >}}), or start at the
[CLI docs](/docs/cli/).

## Preview environments: who can use them today

Preview environments run on the project's own clusters ([Where Holos runs](/clusters/)).
Today a person can use them only once the maintainer adds them as a member of
the cluster `marina`. There is no public sign-up.

To ask for access, [book a briefing]({{< param booking_url >}}), or
[open an issue](https://github.com/holos-run/distro/issues/new) on
holos-run/distro and say what you want to try.

## An Onyx preview from fly launch

This walkthrough ran end to end on `marina` on
2026-12-04. It needs a member's access to that cluster, so you cannot run it
without asking first.

The goal is a preview environment that feels like `fly launch` and
`fly deploy`, and costs almost nothing while nobody looks at it. The demo app
is [Onyx](https://github.com/holos-run/onyx-foss), an AI assistant, from
holos-run's fork of `onyx-dot-app/onyx-foss`, whose top-level license is
MIT. Holos builds Onyx's backend from that fork. The web UI is DanswerAI's own
published image, which Holos neither builds nor publishes. If DanswerAI asks,
Holos strips the remaining enterprise pieces from anything it ships. Holos
claims nothing of Onyx's enterprise edition.

### What happens

1. `fly launch --kind onyx-standalone`, in a checkout of the fork, makes the
   app and its own PostgreSQL database.
2. `fly deploy` builds the backend and runs Onyx as one Machine of four
   containers: nginx, the API server, the MCP server and the web UI.
3. You open the app's URL, sign in, and chat with Claude Haiku.
4. Left idle for about five minutes, the preview suspends. The next request
   wakes it.
5. `fly apps destroy` removes the app, its database and everything the
   platform made for it.

### The model key never enters the preview

Nothing runs a model in the cluster for chat. Onyx calls Claude Haiku at
Anthropic. Onyx stores only the word `placeholder` as its key. On the way out,
the platform's egress gateway puts the real key into the request. The key is
never in the preview, its fly secrets or its database. The test run checked
its secrets and its database: neither held the key.

The same gateway allows only the hosts the app's kind lists. In the test, a
request to a host not on the list failed.

### The commands

You need:

- A member's access to `marina`.
- The `kubectl-machines` plugin, a signed release from
  [holos-run/machines-api-release](https://github.com/holos-run/machines-api-release).
  Its source is private.
- Docker on your machine. Every build is local.
- The cluster's private root, trusted on your machine. The steps are in a
  private repository, so members get them from the maintainer.
- Your machine's network set to refuse connections to LaunchDarkly and
  Sentry with a reset, not to drop them.

[A member's first app](https://github.com/holos-run/distro/blob/main/holos/README.md#a-members-first-app)
says more about each.

Build `fly` from the holos-run fork of flyctl, which adds `--kind`:

```sh
git clone -b holos-2026-12-03 https://github.com/holos-run/flyctl
cd flyctl
b=github.com/superfly/flyctl/internal/buildinfo
CGO_ENABLED=0 go build -tags production -o ~/.local/bin/fly \
  -ldflags "-X $b.buildVersion=0.5.19-holos.2 -X $b.commit=$(git rev-parse --short HEAD) -X $b.buildDate=$(git log -1 --format=%cI)" .
```

Sign in, and point `fly` at the cluster rather than a hosted service:

```sh
kubectl machines login --server https://machines-api.marina.bank.internal
eval "$(kubectl machines env)"
```

Run the `eval` line again before each `fly launch` and each `fly deploy`.
Never run `fly` in a shell without it: `fly` would send your token to the
upstream hosted service.

See the kinds of app the platform offers:

```sh
fly kinds list
fly kinds show onyx-standalone
```

Launch, deploy, and later destroy the preview, from the fork's `backend/`:

```sh
git clone -b holos-2026-12-04 https://github.com/holos-run/onyx-foss
cd onyx-foss/backend
fly launch --kind onyx-standalone \
  --config ../deployment/fly/fly.standalone.toml --copy-config \
  --name <app> --org marina --ha=false --no-deploy --yes
fly deploy -a <app> --config ../deployment/fly/fly.standalone.toml --ha=false
fly apps destroy <app> --yes
```

`fly launch` writes a `[holos]` section with the kind into `fly.toml`. Only
the holos-run `fly` reads it.

Once the app answers, sign in, create the first Onyx account, and add an
Anthropic provider in Onyx's admin settings with the key `placeholder` and
the model Claude Haiku 5.5.

### What the test run showed

| Step | Result |
| --- | --- |
| Launch | The app was made in 36 seconds. |
| Deploy | It finished in 83 seconds and printed the app's real URL. |
| First page | Ready about 90 seconds after the deploy, once the database migrations finished. |
| Chat | Claude Haiku answered. The key was in none of the preview, its secrets or its database. |
| Idle and wake | Suspended after about five and a half minutes idle. A reload brought the page back in about 7 seconds, sign-in included. |
| Destroy | Done in 48 seconds, with nothing left behind. |

### Known gaps

- Only one Onyx preview of this kind can run on the cluster at a time.
- The deploy does not print a line for each image it copies.
- A deploy refused for an image from a registry not on the list prints the
  reason twice, and leaves a failed release behind.
- `fly` still prints a few lines that point at the upstream hosted service.
- `fly launch` rewrites the fork's `fly.toml` and drops its comments.
- The book-search tool from the original demo plan is not in the preview yet.
- Onyx's own guard against server-side requests blocks its web fetches inside
  a preview, even to an allowed host.

Next, several previews will share one persistence layer, so a preview holds
no data of its own and costs only its snapshot while idle. That work is
planned.
