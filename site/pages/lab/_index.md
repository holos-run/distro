---
title: "The lab"
description: >
  The clusters a capability's "In the lab" status refers to.
---

The lab is the garage: the Kubernetes clusters {{< lab-clusters >}}, Talos on
virtual machines on three Proxmox hosts in the maintainer's garage. It is where
Holos is built and tried out. It is not a customer's production environment.

A capability is **In the lab** when the distro's cluster registry renders every
one of its components for at least one lab cluster: the manifests are
generated from the CUE in `holos/` and committed, and Argo CD syncs them to
that cluster. The status is worked out from the registry each time the site is
built. It does not say a smoke test has passed.

`tidepool`, the cluster a newcomer brings up on their own machine, is not part
of the lab, and no status counts it.
