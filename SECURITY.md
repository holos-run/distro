# Security policy

## Reporting a vulnerability

<!-- Private vulnerability reporting must be enabled on holos-run/distro
(Settings, Code security) before this merges; the distro link below fails
until it is. It is already enabled on holos-run/holos. -->

Report a vulnerability privately with GitHub's private vulnerability
reporting. Do not open a public issue.

- In this repository, the Holos distro:
  <https://github.com/holos-run/distro/security/advisories/new>
- In the `holos` CLI:
  <https://github.com/holos-run/holos/security/advisories/new>

The report goes to the maintainer, Jeff McCune, and stays private until it is
published.

## What happens after a report

There is no written response process yet: no response time, no advisory feed
and no list of affected releases. The distro has one maintainer: every commit has the same author
(`git log --format='%an' | sort -u`; [`AGENTS.md`](AGENTS.md)). A fix lands as a pull request, like any other
change.

## Supported versions

Releases are tags `v*`, with notes in [`docs/releases/`](docs/releases/).
There are no maintenance branches: a fix lands on `main`.

## Signed commits and releases

The garage's clusters sync `main` only when its head commit is signed by a key
in [`holos/signing-keys/`](holos/signing-keys/) ([`holos/README.md`](holos/README.md),
Signed commits). Release tags are signed with the maintainer's key,
`7716CCA9F8F7BE25`.
