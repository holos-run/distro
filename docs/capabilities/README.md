# Capabilities

A capability is what the distribution does for a platform, such as identity
for people and agents or a zero-trust network, built from components that
upstream projects and their vendors make. The list, with each capability's
components, projects, vendors and status, is on the website at
[holos.run/capabilities](https://holos.run/capabilities/).

The capabilities are defined in CUE in
[`holos/capabilities/`](../../holos/capabilities/). Each names its verb
(secure, contain, control, monitor or evaluate) or the platform group, a
one-line outcome, the components that deliver it as the registry knows them,
the upstream projects, and the vendors who publicly sell a commercial offer on
those projects, each with the URL of that offer.

The status is not written by hand. `cue export` works it out from the cluster
registry, `clusterRegistry` in [`holos/registry.cue`](../../holos/registry.cue):
a capability is "In the lab" when every one of its components renders on at
least one cluster of the garage, the lab site in
[`holos/clusters.cue`](../../holos/clusters.cue), and "Planned" otherwise.
tidepool, a newcomer's laptop cluster, is not in the lab. A rendered component
is not proof that it works, so the site claims no more than "In the lab" until
a smoke test is added.

The prose of each capability's page is in this directory, one file per
capability named by its slug, such as [`identity.md`](identity.md). Each has
three sections, `## What it does`, `## How Holos delivers it` and
`## Evidence`, which the page places around what it renders from the CUE:
the projects and vendors after the first, the components and their lab
clusters after the second. The files carry `docsite: false`, so the docs do
not publish them a second time; the site mounts them for the capability
pages (`site/pages/capabilities/_content.gotmpl`), and a build fails when a
capability has no file or a file lacks a section. The status, the lists of
projects and vendors and the table of components come from the CUE alone,
and the prose does not list them again.

To change a capability, edit `holos/capabilities/capabilities.cue` and run
`cue vet -c ./capabilities` in `holos/`. It fails when a vendor has no offer URL,
when a component is not one the registry knows, or when a capability that is
not planned names no component. `hack/site.sh` exports the data for the site.
