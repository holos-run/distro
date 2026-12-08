---
title: Glossary
weight: 70
---
This page describes the terms used within the context of Holos. The terms of the
distribution built on Holos, such as sites, clusters and variants, are in the
[distro glossary]({{< relref "/docs/glossary.md" >}}), which this page does not repeat.

## TaskSet

A TaskSet is the resource a v1beta1 component produces. It holds the component's
[Tasks]({{< relref "/docs/cli/v1beta1/api/core.md#type-task" >}}) in `spec.tasks`,
a struct keyed by task name, and replaces the BuildPlan. Holos merges the
TaskSets of all components into one platform-wide graph of tasks.
See [TaskSet]({{< relref "/docs/cli/v1beta1/api/core.md#type-taskset" >}}).

## Task

A Task is the single unit of work in a TaskSet. Its kind says what it does:
`Resources`, `Helm`, `File`, `Kustomize`, `Join`, `Command` or `Artifact`.
A task names the tasks it needs in `dependsOn`, which makes the order explicit.
A Task replaces the Generator, Transformer and Validator of v1alpha6, and a
validator is a `Command` task that takes inputs and writes no output.
See [Task]({{< relref "/docs/cli/v1beta1/api/core.md#type-task" >}}).

## Component key

The component key is the name of a component in `platform: components`, such as
`podinfo`. It is unique within a platform, unlike a component's path or `name`,
because a platform can render the same component more than once. Holos names a
task in the platform's graph by the component key, a colon and the task name,
such as `podinfo:helm`.

## BuildPlan

A term of v1alpha5 and v1alpha6. The BuildPlan was the resource a component
produced, listing its Generators, Transformers and Validators. In v1beta1 the
[TaskSet](#taskset) replaces it.

## Generator

A term of v1alpha5 and v1alpha6. A Generator produced a manifest from a Helm
chart, CUE resources or a file. In v1beta1 a `Helm`, `Resources` or `File`
[Task](#task) does this.

## Transformer

A term of v1alpha5 and v1alpha6. A Transformer changed the output of earlier
steps, with Kustomize or by joining them. In v1beta1 a `Kustomize` or `Join`
[Task](#task) does this.

## Validator

A term of v1alpha5 and v1alpha6. A Validator checked the rendered manifests
against a policy. In v1beta1 a `Command` [Task](#task) with inputs and no output
does this.

## Platform

In Holos, a Platform is a comprehensive environment configured using the
Kubernetes resource model. It extends beyond traditional Kubernetes
functionality by integrating cloud resources through Crossplane, allowing for a
unified management approach across both Kubernetes and cloud infrastructure. A
Platform typically consists of one Management Cluster, which handles control and
secret management, and one or more Workload Clusters, where application
workloads are deployed and run. This architecture enables a consistent and
scalable approach to managing diverse resources and services within the
cloud-native ecosystem.

## Management Cluster

In the context of Holos, a Management Cluster is a special Kubernetes cluster
that hosts Kubernetes controllers.  For example, cert-manager, Cluster api, and
Crossplane.  A management cluster manages a single platform.  The primary
function of this cluster is to securely store and manage secrets, ensuring the
secure handling of sensitive information such as credentials, API keys, and
other confidential data. The Management Cluster serves as a centralized and
secure control plane for the platform, facilitating the orchestration and
management of other components.

## Workload Cluster

In Holos, a Workload Cluster is a Kubernetes cluster designed to host and run
application workloads. Unlike the Management Cluster, which focuses on control
and secret management, Workload Clusters are dedicated to executing the actual
applications and services. These clusters can vary in size and configuration
based on the specific needs of the applications they support. Workload Clusters
leverage Kubernetes' orchestration capabilities to manage the deployment,
scaling, and operation of containerized applications, providing a flexible and
scalable environment for running production workloads within the platform.

## Platform Form

In Holos, a Platform Form is a customizable web form defined by JSON data. Each
platform within Holos has a unique Platform Form, which serves as an interface
for configuring and managing the platform's settings and resources. Platform
engineers can customize the Platform Form by modifying the underlying CUE
(Configuration Unified Engine) code, allowing for tailored configurations that
meet specific requirements. This flexibility enables platform engineers to
create a user-friendly and specific interface for managing the platform's
components and operations.

## Platform Model

In Holos, the Platform Model represents the collection of values submitted
through the Platform Form. It encapsulates the specific configuration details
and settings defined by the platform engineers, serving as the blueprint for the
platform's setup and operation. The Platform Model is essential for translating
the customized options and parameters from the Platform Form into actionable
configurations within the Holos ecosystem, ensuring that the platform operates
according to the specified requirements and guidelines.

## Secret Store

In Holos, a SecretStore is a repository for securely storing and managing
sensitive data such as passwords, API keys, and other confidential information.
It is compatible with any secret store supported by the External Secrets
Operator. By default, the management cluster serves as the SecretStore to
minimize dependencies and simplify the architecture. This setup ensures that
secrets are managed in a secure and centralized manner, aligning with the
overall security framework of the platform.

## Service Mesh

In Holos, a Service Mesh is a dedicated infrastructure layer for managing,
observing, and securing service-to-service communications within a microservices
architecture. It typically includes features such as load balancing, traffic
routing, service discovery, and security policies like mutual TLS and access
control. The Service Mesh abstracts these functionalities away from the
application code, providing a centralized control plane for managing the
interactions between microservices. This facilitates better observability,
resilience, and security in complex, distributed environments.

## Zero Trust

In the context of Holos and broader security practices, Zero Trust is a security
model that assumes no implicit trust is granted to any user, system, or
component inside or outside the network. Instead, every request for access is
treated as potentially malicious, and verification is required at every stage.
This model enforces strict identity verification, continuous monitoring, and
least-privilege access policies.
