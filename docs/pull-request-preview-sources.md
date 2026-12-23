---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Previews of pull requests: connect a repository

This page is for a platform engineer. It says how to connect a GitHub repository to
a project, so that each of its pull requests gets a running copy of the app
([Write a recipe](pull-request-previews.md)). It is the capability
`pull-request-previews` of
[Capabilities that a project uses with an object](project-capabilities.md).

## How it works

`capabilities-worker` runs in the namespace of the platform's own Temporal workers.
Each minute it asks GitHub for the open pull requests of each `PreviewSource`. The
cluster takes no request from GitHub. For each eligible pull request it makes a
`Preview` in the source's project, and runs one workflow for it: check the recipe,
find the images, take a slot, make the `Workload` objects, comment. When the pull
request closes, it removes all of it.

It shares nothing with the older [PR previews](pr-previews.md): it has a GitHub App,
a comment and a project of its own.

| What the worker may do | Where |
| --- | --- |
| Find the sources | the whole cluster |
| Make and delete `Preview` and `Workload` objects, and write the status of a `Preview` and of a source | each project under `previews: projects` |
| Read contents and metadata, and write to pull requests | the repositories of the sources, with a token that lives one hour |

It can read no Secret of a project.

## Set it up once

1. **Make a GitHub App** for the organization, with read access to contents and
   metadata, write access to pull requests, no webhook and no events. Give it the
   slug that `previews: app` of the cluster has, `holos-capability-previews` unless
   it is set.
2. **Put its Secret in the management namespace**, `<app>-github-app`, with the keys
   `appId`, `installationId` and `privateKey`.
3. **Pin the worker** (`capabilities.worker` in `holos/pins/<cluster>.cue`).
4. **Pick the provider** in `holos/clusters.cue`:

   ```cue
   capabilities: offered: "pull-request-previews": provider: "temporal"
   ```

   It needs `agent-substrate` as the provider of `workloads`.

## Connect a repository

1. **Install the App on the repository.** All repositories have one owner, since a
   token is of one installation.
2. **Offer the project both capabilities**, `pull-request-previews` and `workloads`
   (`projects`, under `offered`). The project must be claimed in Git, since only
   such a project has URLs for its workloads.
3. **Add the source**:

   ```cue
   capabilities: previews: projects: "my-project": web: {
   	repository: "https://github.com/example/app"
   	baseBranch: "main"
   	recipe:     ".holos/preview.yaml"
   	eligible: {
   		authors: ["my-agent[bot]"]
   		label: "preview"
   	}
   	limits: {
   		previews: 3
   		imagePrefixes: ["ghcr.io/example/"]
   		hosts: ["api.example.com"]
   	}
   }
   ```

4. **Check it.** `kubectl -n my-project get previewsource` shows `Ready` within a
   minute or two. If not, its message says what the worker could not read.

| Field | What it holds |
| --- | --- |
| the name, `web` | the start of each preview's name, `web-pr-42`, and so of its URL. At most 40 characters, and there once on a cluster |
| `eligible.authors` | accounts whose pull requests always get a preview. A listed account may also name the person it works for, with a line `Developer: <name>` in the pull request, which the status of the `Preview` shows |
| `eligible.label` | the label with which a maintainer gives a preview to a pull request of someone who may not push. GitHub lets only people with the triage role set a label |
| `secrets` | the Secrets of the project that a recipe may take: `{name: <what the recipe calls it>, secretRef: name: <the Secret>}`. Anyone who may open an eligible pull request can print such a Secret |
| `limits.previews` | the most previews at one time. One more waits, and says so |
| `limits.imagePrefixes`, `limits.hosts` | what a recipe may name. The limits of the cluster hold too, and are never widened |

A pull request of a fork never gets a preview, whoever opened it.

## Take it away

**First the source, then the project.** Take the source out and leave its project's
entry, such as `"my-project": {}`. The worker removes the previews within a few
minutes. Then take out the entry, which is the worker's right in the project. In
the other order the `Preview` objects cannot be deleted.

To stop a single preview, close the pull request or take its label off. A `Preview`
that someone deletes while its pull request is open is made again.

## When it does not work

| What you see | Look at |
| --- | --- |
| No comment and no `Preview` | the status of the `PreviewSource`. If it is `Ready`, the pull request is not eligible, or is for another branch |
| The source says that it has no token | `kubectl -n <management namespace> get githubaccesstoken,externalsecret`, and the App's Secret |
| `NotEligible`, and the author may push | the App must be installed on the repository |
| `Failed`, `StepFailed` | the message of the `Preview` says which step. The worker tries again each minute |
| `Failed`, `WorkloadFailed` | the message names the workload. Then read its log |
| A `Preview` that does not change | its workflow, `preview/<project>/<name>`, in the Temporal namespace of the worker. You may terminate it. The worker starts it again within half an hour, or at the next change |
