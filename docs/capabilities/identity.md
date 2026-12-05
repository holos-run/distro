---
docsite: false
---

## What it does

People sign in through one identity provider. The groups a person belongs to
are written in git, so a change to who may do what is a commit a reviewer can
read. Agents and other workloads do not sign in as people: each carries an
identity of its own, issued by the cluster to the workload's service account.

## How Holos delivers it

Holos renders Keycloak, its operator and the platform's realm, the platform
controller that keeps the realm's clients and groups, and the authenticator.
Keycloak puts each person's groups, such as the platform owners' group, into
the sign-in tokens it issues. Each person is a small CUE file in
`holos/people/`, and each project names its owners, editors and viewers.

The authenticator puts the Kubernetes API's public address behind a Keycloak
sign-in. It checks the person's token, refuses a request that tries to act
as someone else, and passes the request on as the signed-in person with
their groups. Kubernetes access rules then decide what that person may do.
Administrators' own credentials and workloads inside the cluster reach the
API directly, not through the authenticator.

A change to any of this, a new person, a new group or a new Keycloak
release, is one commit: the CUE and the manifests it renders. Argo CD syncs
that commit to the lab clusters only when a trusted key signed it.

Post-quantum: Holos turns on no post-quantum feature today. When a Keycloak
release brings post-quantum support for its tokens, it reaches a cluster as
a version change in that cluster's pins, rendered and synced as one signed
commit. See [Post-quantum](/post-quantum/).

## Evidence

What an auditor can read today:

- The git history of `holos/people/` and the project files: who was given
  which group, when, and in which signed commit.
- The realm's clients and group mapping, rendered into `holos/deploy/` beside
  the CUE that makes them.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
