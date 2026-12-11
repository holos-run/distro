---
weight: 30
---

# Capabilities

A capability is what the distribution does for a platform, such as identity
for people and agents or a zero-trust network, built from components that
upstream projects and their vendors make. The list, with each capability's
components, projects and vendors, is on the website at
[holos.run/capabilities](https://holos.run/capabilities/).

The capabilities are defined in CUE in
[`holos/capabilities/`](../../holos/capabilities/). Each names its verb
(secure, contain, control, monitor or evaluate) or the platform group, a
one-line outcome, the components that deliver it as the registry knows them,
the upstream projects, and the vendors who publicly sell a commercial offer on
those projects, each with the URL of that offer.

The data carries no status. The site says what each capability does, and its
page lists the components that deliver it.

Each capability has one page in this directory, named by its slug, such as
[`identity.md`](identity.md). holos.run publishes it at
`/capabilities/<slug>/` under the
[docsite contract](https://github.com/holos-run/holos.run/blob/main/docs/contract.md). The front matter of the
page is made from the CUE by `go generate ./...`
([`cmd/capability-pages`](../../cmd/capability-pages/)), and is committed. Do
not edit it by hand. The prose below it is written by hand, in three sections,
`## What it does`, `## How Holos delivers it` and `## Evidence`. The site
places the projects and vendors after the first section and the components
after the second. The prose does not list them again.

To change a capability, edit `holos/capabilities/capabilities.cue`, run
`cue vet -c ./capabilities` in `holos/`, then `go generate ./...` at the root.
The vet fails when a vendor has no offer URL, when a component is not one the
registry knows, or when a capability that is not planned names no component.
To add a capability, write its page first, with the three sections, since
`go generate ./...` fails for a capability with no page. CI fails when
`go generate ./...` changes a page, and `go tool docsite check docs` checks
each page against the contract.
