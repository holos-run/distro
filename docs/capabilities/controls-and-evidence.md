---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Controls contract and evidence
group: evaluate
weight: 10
outcome: 'Planned: a contract stating each control the platform claims, and one schema for the evidence that it holds.'
planned: true
components: []
projects: []
vendors: []
---

## What it does

Planned. The intent is a contract that states each control the platform
claims, and one schema for the evidence that the control holds, written for
auditors and regulators. Each company fills the contract with its own
controls. Nothing in the distribution delivers it yet.

## How Holos delivers it

Nothing yet. The first step is a choice of format, made on a worked example:
one control from the FINOS Common Cloud Controls catalog, checked against one
component. The candidates are Gemara, the OpenSSF model for automated
governance, risk and compliance, with OSCAL as an export, or OSCAL alone.

## Evidence

None yet. Until the contract exists, the page of each part of the foundation
lists the evidence the platform leaves today, such as the git history of
signed changes and Argo CD's sync status.
