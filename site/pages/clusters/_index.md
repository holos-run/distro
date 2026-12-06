---
title: "Where Holos runs"
description: >
  Holos Distro on any conformant Kubernetes cluster, and the clusters the
  project builds and tests it on.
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

## The project's own clusters

The project builds and tests Holos on self-hosted Talos Kubernetes clusters on
three venerable Dell R620 servers. Each server has Intel hardware: two Intel Xeon E5-2670 processors with
16 cores and 256 GiB of memory per server, and a high-speed 25 Gb/s network
link between each pair of the triad.

The Talos clusters run as virtual machines on Proxmox on these three Dell
servers.

The Holos project founder considers it production-quality hardware, and very
efficient for a co-located datacenter. We thank Dell and Intel for hardware
that is still good enough to build and test a distribution after 13 years of
service life.  Jeff and Open Infrastructure Operations LLC would like to
partner with Dell and Intel, and we welcome a conversation.

Holos and the Bank of Holos reference platform, which the distribution is built from, have run in production platforms since late 2024 and early 2025.

`tidepool`, the cluster newcomer, brings up locally on your laptop.
