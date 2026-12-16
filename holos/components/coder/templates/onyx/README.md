# The onyx template

The Coder template of the heavy Onyx workspace. `main.tf` writes one
`OnyxWorkspace` in the `tax-assistant` namespace, and KRO expands it into the
workspace's pod, its home volume and its NetworkPolicy from the
`ResourceGraphDefinition` `onyx-workspace` in `../../coder.cue`. The pod spec
is there, not here.

The render does not read this directory, and Argo CD does not sync it: a
platform owner pushes it to Coder by hand. [docs/coder.md](../../../../../docs/coder.md)
says how, and how a developer opens a workspace and starts Onyx.
