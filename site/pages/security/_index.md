---
title: "Security"
description: "How to report a vulnerability, and how commits and releases are signed."
---

## Report a vulnerability

Report it privately on GitHub. Do not open a public issue.

- For the distribution, holos-run/distro:
  [report a vulnerability](https://github.com/holos-run/distro/security/advisories/new).
- For the `holos` CLI, holos-run/holos:
  [report a vulnerability](https://github.com/holos-run/holos/security/advisories/new).

The report goes to the maintainer, Jeff McCune, and stays private until it is
published. The repository's
[`SECURITY.md`](https://github.com/holos-run/distro/blob/main/SECURITY.md) says
the same.

## What happens after a report

There is no written response process yet: no response time, no advisory feed
and no list of affected releases. Holos is one maintainer's project today (see
[About](/about/)). A fix lands as a pull request, like any other change.

## Signed commits

The lab's clusters deploy only signed commits. Argo CD syncs `main` only when
the commit at its head is signed by a key the cluster trusts. A head that is
unsigned, or signed by any other key, stops every Application, and nothing
syncs until a commit signed by a trusted key is on top.

The lab trusts two keys. Their public keys are in
[`holos/signing-keys/`](https://github.com/holos-run/distro/tree/main/holos/signing-keys).

| Key | Whose | Signs |
| --- | --- | --- |
| `6BEC F977 6F93 E9F8 7BE9 A2B8 7716 CCA9 F8F7 BE25` | Jeff McCune | commits pushed to `main` |
| `9684 79A1 AFF9 27E3 7D1A 566B B569 0EEE BB95 2194` | GitHub's web-flow key | the merge commit of a pull request merged in GitHub |

So a push to `main` needs a trusted key as well as write access to the
repository. A stolen GitHub token alone does not reach the lab's clusters.
The details, and how a cluster sets its own keys, are in
[`holos/README.md`, Signed commits](https://github.com/holos-run/distro/blob/main/holos/README.md#signed-commits).

A cluster with no keys has no signature check. `tidepool`, the cluster a
newcomer runs on their own machine, has none once it syncs their own fork.

## Sign-off on every commit

Every commit in a pull request needs a Developer Certificate of Origin
sign-off, a `Signed-off-by` line. A check on each pull request enforces it,
and `main` requires the check to pass. How to sign off is in the
[contributing guide](https://github.com/holos-run/.github/blob/main/CONTRIBUTING.md).

## Releases and pins

- A release is a tag `v*`, signed with Jeff McCune's key above. `v0.1.0` and
  `v0.2.0` are released so far. Check one with `git tag -v v0.2.0` once the key
  is imported.
- Each release has notes in
  [`docs/releases/`](https://github.com/holos-run/distro/tree/main/docs/releases).
- The `holos` CLI a render installs is pinned to a release and checked against
  its SHA-256, in `holos/tools.sh`.
- The forks the distribution builds from are pinned to full commit SHAs, never
  to a tag or a branch
  ([`docs/forks.md`](https://github.com/holos-run/distro/blob/main/docs/forks.md#pins)).
