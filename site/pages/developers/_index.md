---
title: "Developers"
description: >
  Start with a coding agent, llms.txt and AGENTS.md, or the CLI quick start.
---

Holos is a Kubernetes platform written in CUE. You can try it today on your
own machine, with no account with us and no access from us. This page says where to
start, and who can use a cluster with preview environments today.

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
