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

The prose of each capability's page is in this directory, one file per
capability named by its slug, such as [`identity.md`](identity.md). Each has
three sections, `## What it does`, `## How Holos delivers it` and
`## Evidence`, which the page places around what it renders from the CUE:
the projects and vendors after the first, the components after the second. The
files carry `docsite: false`, so the docs do not publish them a second time; the site mounts them for the capability
pages (`site/pages/capabilities/_content.gotmpl`), and a build fails when a
capability has no file or a file lacks a section. The lists of projects,
vendors and components come from the CUE alone, and the prose does not list them
again.

To change a capability, edit `holos/capabilities/capabilities.cue` and run
`cue vet -c ./capabilities` in `holos/`. It fails when a vendor has no offer URL,
when a component is not one the registry knows, or when a capability that is
not planned names no component. `hack/site.sh` exports the data for the site.
