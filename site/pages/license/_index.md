---
title: "License"
description: "The licenses of the Holos distribution, the holos CLI and the projects they integrate."
---

## Holos

| Project | License | Where it says so |
| --- | --- | --- |
| The Holos distribution, [holos-run/distro](https://github.com/holos-run/distro) | Apache License 2.0 | [`LICENSE`](https://github.com/holos-run/distro/blob/main/LICENSE), [`NOTICE`](https://github.com/holos-run/distro/blob/main/NOTICE) |
| The `holos` CLI, [holos-run/holos](https://github.com/holos-run/holos) | Apache License 2.0 | [`LICENSE`](https://github.com/holos-run/holos/blob/main/LICENSE) |

The distribution's `NOTICE` names the copyright holder, Open Infrastructure
Operations LLC. There is no Contributor License Agreement: contributors sign
off each commit under the
[Developer Certificate of Origin](/blog/developer-certificate-of-origin/).

## The projects Holos integrates

Holos integrates other open source projects. Each ships under its own license,
and Holos does not change it. The distribution renders each project's own
published releases wherever it can, pinned to exact versions.

Some projects are built from forks in the holos-run organization, which carry
changes upstream has not taken yet. Each fork keeps its upstream's license.

| Fork | Upstream | License, as GitHub reports it |
| --- | --- | --- |
| [holos-run/substrate](https://github.com/holos-run/substrate) | [agent-substrate/substrate](https://github.com/agent-substrate/substrate) | Apache-2.0 |
| [holos-run/kagent](https://github.com/holos-run/kagent) | [kagent-dev/kagent](https://github.com/kagent-dev/kagent) | Apache-2.0 |
| [holos-run/flyctl](https://github.com/holos-run/flyctl) | [superfly/flyctl](https://github.com/superfly/flyctl) | Apache-2.0 |
| [holos-run/onyx-foss](https://github.com/holos-run/onyx-foss) | [onyx-dot-app/onyx-foss](https://github.com/onyx-dot-app/onyx-foss) | MIT |

holos-run publishes images built from the Substrate and kagent forks, and a
Temporal server image built in the distribution's own repository, to
`ghcr.io/holos-run`. Each is under the license of the project it is built from.
