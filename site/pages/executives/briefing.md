---
title: "Holos: a one-page briefing"
linkTitle: "One-page briefing"
description: >
  For executives at banks and other regulated companies. It prints on one
  page, to read in two minutes and pass on.
weight: 10
page_class: hr-briefing
---

## The problem

Post-quantum cryptography and agentic AI reach a regulated company through its
vendors, and the vendors ship faster than most platforms can take a change.
Post-quantum changes how a platform encrypts: the key exchange, the cipher
suites, the certificates and the versions of the components that carry them.
A package cannot configure itself. Each project ships its own settings, but
only the platform knows how the projects must fit together.

## What Holos is

Holos integrates CNCF projects and the work of their enterprise vendors into
one governed distribution. You run it on your own infrastructure. Holos is to
Kubernetes and the CNCF what Debian is to Linux: it distributes the
integration layer, how the projects are configured to work together. A change
to the whole platform is one reviewed change, committed to git, signed, and
deployed only after Argo CD verifies the signature.

## Capabilities

**In the lab** means the platform renders every component of a capability for
at least one cluster in the founder's lab, which is not a customer's
production. **Planned** means it is not in the lab yet. The status is worked
out from the platform's cluster registry each time the site is built.

{{< capabilities compact="true" >}}

## Post-quantum

Holos sets no post-quantum option today: the only post-quantum key exchange
on is Go's default in the Holos services, which Holos leaves as it is. Your
vendors build the post-quantum cryptography, and when one ships a feature,
adopting it is the same reviewed, signed change as any other.

## Who is behind it

Holos comes from [Jeff McCune](https://www.linkedin.com/in/jeffmccune/),
co-author of *Pro Puppet* (2011), who has worked on configuration management
since Puppet's early days in 2006. In his words, as founder: "A neocloud's
platform team has used Holos since January 2025 to spin up clusters and
resources for its customers. A large financial, legal, and accounting services
enterprise has deployed Holos to integrate vendor software and acquired
businesses into its platform." That use is of the `holos` tool and its approach
and the reference platform the Holos Distribution is based on.

**Today and planned.** The distribution runs in the founder's lab and has
production roots through the shared Bank of Holos reference platform.  The plan
is to solidfy the distribution into a set of interface contracts vendors and
adopters can trust and rely on.

## Next steps

1. Read this briefing.
2. The executive deck: [holos.run/briefing](/briefing/)
3. Book a briefing with Jeff McCune: [{{< param booking_url >}}]({{< param booking_url >}})
