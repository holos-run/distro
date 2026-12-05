---
title: "About"
description: "Who is behind Holos, how it is used today, and how to reach the maintainer."
---

## Who is behind Holos

Holos comes from Jeff McCune, co-author of *Pro Puppet* (2011), who has worked
on configuration management since Puppet's early days.

- At Ohio State's mathematics department, from 2004 to 2008, he replaced
  cfengine with Puppet.
- In June 2007 he gave an invited talk on Puppet in the Mac IT track of Apple's
  WWDC. Nigel Kersten told on RedMonk Radio (episode 48, 2008) how his team at
  Google tried Puppet during that talk and went on to run it across Google's
  Macs.
- He co-wrote *Pro Puppet* with James Turnbull, published in 2011.

Open Infrastructure Services, Jeff's company, stewards Holos. The copyright
holder named in the distribution's
[`NOTICE`](https://github.com/holos-run/distro/blob/main/NOTICE) is Open
Infrastructure Operations LLC.

## Use in production

The maintainer's statement, which the repository cannot show:

> Holos is used in production. A neocloud's platform team has used Holos since
> 2025 to spin up clusters and resources for its customers. A large enterprise
> has deployed Holos to integrate vendor software and acquired businesses into
> its platform efficiently and smoothly, and has decided to integrate future
> acquisitions, both vendor software and other assets, using Holos. This
> repository, the Holos distro, packages that approach as a distribution.

Neither user is named here. "Holos" in the statement is the `holos` tool and
the approach of rendering a platform from CUE. The distribution is younger than
that use, and is not itself what runs there.

## The distribution today

- It is one maintainer's project: every commit has the same author.
- Its repository, [holos-run/distro](https://github.com/holos-run/distro), was
  created in October 2026.
- It is released as signed tags, `v0.1.0` and `v0.2.0` so far, with notes in
  [`docs/releases/`](https://github.com/holos-run/distro/tree/main/docs/releases).
- It runs on four clusters in the maintainer's [lab](/lab/). It has no
  production reference yet, and it has never run on a cloud.
- Its contracts still change between commits, with no deprecation period.

[`AGENTS.md`](/docs/agents/) says how to check each of these in the repository.
How it is licensed is on the [License](/license/) page, and how it handles
security on the [Security](/security/) page.

## Contact

- [Book a briefing]({{< param booking_url >}}) with Jeff McCune.
- [Jeff McCune on LinkedIn](https://www.linkedin.com/in/jeffmccune).
- Ask in the open on [Discord](https://discord.gg/JgDVbNpye7) or
  [GitHub](https://github.com/holos-run/distro).
