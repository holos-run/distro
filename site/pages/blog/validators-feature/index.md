---
# Ported from holos-run/holos doc/website/blog/2024-11-25-validators.mdx.
title: "Validators added in Holos v0.101.0"
slug: validators-feature
date: 2024-11-25T00:00:00Z
author: "[Jeff McCune](https://github.com/jeffmccune)"
tags: [holos, feature]
description: "Validators are useful to enforce policy and catch Helm errors."
---

We've added support for [Validators] in [v0.101.0].  Validators are useful to
enforce policies and ensure consistency early in the process.  This feature
addresses two primary use cases:

1. Prevent insecure configuration early in the process.  For example, prevent
Helm from rendering a `Secret` which would otherwise be committed to version control.
2. Prevent unsafe configuration by validating manifests against Kubernetes core
and custom resource type definitions.

Check out the [Validators] tutorial for examples of both use cases.

[Validators]: https://holos.run/docs/v1alpha5/tutorial/validators/
[v0.101.0]: https://github.com/holos-run/holos/releases/tag/v0.101.0

<!--more-->

```mermaid
---
title: Rendering Overview
---
graph LR
    Platform[<a href="https://holos.run/docs/v1alpha5/api/author/#Platform">Platform</a>]
    Component[<a href="https://holos.run/docs/v1alpha5/api/author/#ComponentConfig">Components</a>]

    Helm[<a href="https://holos.run/docs/v1alpha5/api/author/#Helm">Helm</a>]
    Kustomize[<a href="https://holos.run/docs/v1alpha5/api/author/#Kustomize">Kustomize</a>]
    Kubernetes[<a href="https://holos.run/docs/v1alpha5/api/author/#Kubernetes">Kubernetes</a>]

    BuildPlan[<a href="https://holos.run/docs/v1alpha5/api/core/#BuildPlan">BuildPlan</a>]

    ResourcesArtifact[<a href="https://holos.run/docs/v1alpha5/api/core/#Artifact">Resources<br/>Artifact</a>]
    GitOpsArtifact[<a href="https://holos.run/docs/v1alpha5/api/core/#Artifact">GitOps<br/>Artifact</a>]

    Generators[<a href="https://holos.run/docs/v1alpha5/api/core/#Generator">Generators</a>]
    Transformers[<a href="https://holos.run/docs/v1alpha5/api/core/#Transformer">Transformers</a>]
    Validators[<a href="https://holos.run/docs/v1alpha5/api/core/#Validator">Validators</a>]
    Files[Manifest<br/>Files]

    Platform --> Component
    Component --> Helm --> BuildPlan
    Component --> Kubernetes --> BuildPlan
    Component --> Kustomize --> BuildPlan

    BuildPlan --> ResourcesArtifact --> Generators
    BuildPlan --> GitOpsArtifact --> Generators

    Generators --> Transformers --> Validators --> Files
```

Validators complete the core functionality of the Holos manifest rendering
pipeline.  We are seeking design partners to help enhance Generators and
Transformers.  Validators are implemented using a generic `Command` kind, and
we're considering a similar kind for Generators and Transformers.  Please
connect with us if you'd like to help design these enhancements.
