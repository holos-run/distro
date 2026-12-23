---
weight: 30
---

# Foundation

The foundation is what capabilities and controls stand on: identity,
certificates, a zero-trust network, signed delivery and the like. It is made
of components, which upstream projects and their vendors build and the
distribution configures to work together. The list, with the components,
projects and vendors of each part, is on the website at
[holos.run/foundation](https://holos.run/foundation/).

Three words, each with one meaning:

- The **foundation** is what the other two stand on. Nearly all of the
  distribution is foundation today.
- A **capability** is something a platform team offers to product teams who
  claim projects that host the capability, such as static sites.
- A **control** is something that is true of the whole platform, such as
  deploying only signed changes. The platform team turns it on, and it holds
  for everyone.

The distribution is the foundation together with the capability definitions
that ship in it, which are added on top over time.
[holos.run/capabilities](https://holos.run/capabilities/) says more about
capabilities and controls.

## Change a part of the foundation

The parts are defined in CUE in
[`holos/capabilities/`](../../holos/capabilities/). That directory, this one,
the page type and the generator keep the name the list had before, and hold
the foundation all the same. Each part names its verb (secure, contain,
control, monitor or evaluate) or the platform group, a one-line outcome, the
components that deliver it as the registry knows them, the upstream projects,
and the vendors who publicly sell a commercial offer on those projects, each
with the URL of that offer. The site shows the group `control` as Govern, so
that nobody takes it for the list of controls.

The data carries no status. The site says what each part does, and its page
lists the components that deliver it.

Each part has one page in this directory, named by its slug, such as
[`identity.md`](identity.md). holos.run publishes it at
`/foundation/<slug>/` under the
[docsite contract](https://github.com/holos-run/holos.run/blob/main/docs/contract.md). The front matter of the
page is made from the CUE by `go generate ./...`
([`cmd/capability-pages`](../../cmd/capability-pages/)), and is committed. Do
not edit it by hand. The prose below it is written by hand, in three sections,
`## What it does`, `## How Holos delivers it` and `## Evidence`. The site
places the projects and vendors after the first section and the components
after the second. The prose does not list them again.

To change a part, edit `holos/capabilities/capabilities.cue`, run
`cue vet -c ./capabilities` in `holos/`, then `go generate ./...` at the root.
The vet fails when a vendor has no offer URL, when a component is not one the
registry knows, or when a part that is not planned names no component.
To add a part, write its page first, with the three sections, since
`go generate ./...` fails for a part with no page. CI fails when
`go generate ./...` changes a page, and `go tool docsite check docs` checks
each page against the contract.
