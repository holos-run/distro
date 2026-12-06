---
title: "Holos"
linkTitle: "Home"
description: >
  A non-commercial, open source distribution of the CNCF landscape for
  regulated companies, run in your own cloud accounts: the capabilities
  projects and vendors build, integrated into one governed platform.
---

{{< blocks/cover title="One governed distribution of the CNCF landscape, in your own cloud accounts" height="auto" color="dark" >}}
<p class="lead mt-4">
Holos integrates the projects of the CNCF landscape into one holistic, governed
distribution. It runs in your company's own cloud landing zone accounts, not on
infrastructure of a vendor.
</p>
<p>
Vendors build and deliver new capabilities, such as post-quantum security and
agentic AI, and they reach you through the distribution. Holos builds no
cryptography of its own.
<a href="/post-quantum/">Read how post-quantum support reaches you</a>.
</p>
<p>
Holos is non-commercial and open source. As Debian and Ubuntu are for Linux,
Holos is for the CNCF and the commercial distributions derived from it.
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
only the platform knows how the projects must fit together. Holos distributes
the integration layer: how the projects are configured to work together. It uses each
project's own published releases wherever it can, pinned to exact versions. A
change to the whole platform is one reviewed change, committed to git, signed,
and deployed only after Argo CD verifies the signature.

Holos comes from Jeff McCune, co-author of *Pro Puppet* (2011), who has worked
on configuration management since Puppet's early days.
{{% /blocks/section %}}

{{% blocks/section color="dark" %}}
## Capabilities

What Holos integrates. **In the lab**
means the platform renders every component of a capability for at least one
cluster in [the lab](/lab/), three Dell servers with Intel hardware that run
Talos in virtual machines on Proxmox, and Argo CD syncs them to that cluster. The lab is where Holos is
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
