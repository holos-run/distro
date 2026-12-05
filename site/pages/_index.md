---
title: "Holos"
linkTitle: "Home"
description: >
  A distribution of the CNCF ecosystem for regulated companies: the
  capabilities projects and vendors build, integrated into one governed
  platform.
---

{{< blocks/cover title="Adopt post-quantum security and agentic AI as fast as your vendors ship them" height="auto" color="dark" >}}
<p class="lead mt-4">
Holos integrates CNCF projects and the work of their enterprise vendors into
one governed distribution. You run it on your own infrastructure.
</p>
<p>
Your vendors build the post-quantum cryptography, and Holos integrates their
work. <a href="/post-quantum/">Read how post-quantum support reaches you</a>.
</p>
<div class="mt-4">
  <a class="btn btn-lg hr-btn-briefing me-3 mb-3" href="/executives/">For executives</a>
  <a class="btn btn-lg hr-btn-briefing me-3 mb-3" href="{{< param booking_url >}}">Book a briefing</a>
  <a class="btn btn-lg btn-outline-light mb-3" href="/developers/">Developers</a>
</div>
{{< /blocks/cover >}}

{{% blocks/section color="secondary" %}}
## Why a distribution

A package cannot configure itself. Each project ships its own settings, but
only the platform knows how the projects must fit together. Holos is to
Kubernetes and the CNCF what Debian is to Linux. It distributes the integration
layer: how the projects are configured to work together. It uses each
project's own published releases wherever it can, pinned to exact versions. A
change to the whole platform is one reviewed change, committed to git, signed,
and deployed only after Argo CD verifies the signature.

Holos comes from Jeff McCune, co-author of *Pro Puppet* (2011), who has worked
on configuration management since Puppet's early days.
{{% /blocks/section %}}

{{% blocks/section color="dark" %}}
## Capabilities

What Holos integrates. **In the lab** means the platform renders every
component of a capability for at least one cluster in the maintainer's
[lab](/lab/), and Argo CD syncs them to that cluster. The lab is where Holos is
built and tried out, not a customer's production. **Planned** means it is not
in the lab yet.

{{< capabilities level="3" >}}
{{% /blocks/section %}}

{{% blocks/section color="secondary" type="row" %}}
{{% blocks/feature icon="fa-solid fa-briefcase" title="For executives" url="/executives/" %}}
Placeholder: the one-page briefing, the deck and a briefing.
{{% /blocks/feature %}}
{{% blocks/feature icon="fa-solid fa-code" title="Developers" url="/developers/" %}}
Placeholder: llms.txt, AGENTS.md and the CLI quick start.
{{% /blocks/feature %}}
{{% /blocks/section %}}
