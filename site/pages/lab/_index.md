---
title: "The lab"
description: >
  Holos Distro on any conformant Kubernetes cluster, and the lab cluster
  that a capability's "In the lab" status refers to.
---

## Any conformant Kubernetes cluster

Holos Distro is a set of reviewed, signed changes to a Kubernetes cluster. It
is designed to run on any conformant Kubernetes cluster, including [Amazon
EKS](https://aws.amazon.com/eks/), [Google
GKE](https://cloud.google.com/kubernetes-engine) and other conformant managed
Kubernetes offerings from Microsoft, Oracle, etc... EKS, GKE and Talos are the
clusters the project builds and develops on.  The project targets all
conformant Kubernetes clusters.

A cloud cluster can differ from Talos. For example, GKE does not let you
replace its network plugin, but EKS and Talos do.  GKE data plane v2 is
effectively Cilium, so all three of Talos, EKS, and GKE are made to operate in
a similar way in production through the Cilium networking data plane. The
distro's documents name each difference, so you can see what changes before you
start.

## The lab

The lab is a self-hosted Talos Kubernetes cluster on three venerable Dell R620
servers. Each server has Intel hardware: two Intel Xeon E5-2670 processors with
16 cores and 256 GiB of memory per server, and a high-speed 25 Gb/s network
link between each pair of the triad.

The Talos clusters run as virtual machines on Proxmox on these three Dell
servers.

The Holos project founder considers it production-quality hardware, and very
efficient for a co-located datacenter. We thank Dell and Intel for hardware
that is still good enough to build and test a distribution after 13 years of
service life.  Jeff and Open Infrastructure Operations LLC would like to
partner with Dell and Intel, and we welcome a conversation.

The lab is where Holos is built and tried out. It is not a customer's
production environment, though Holos has been deployed into production
environments across the world.

## What "In the lab" means

A capability is **In the lab** when the distro's cluster registry renders every
one of its components for at least one lab cluster: the manifests are generated
from the CUE in `holos/` and committed, and Argo CD syncs them to that cluster.
The status is worked out from the registry each time the site is built. It does
not say a smoke test has passed.

`tidepool`, the cluster newcomer, brings up locally on your laptop.
