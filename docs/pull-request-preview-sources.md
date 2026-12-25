---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Previews of pull requests: connect a repository

This page is for a platform engineer. It says how to connect a GitHub repository to
a project in Git, and how to let the owners of projects do it themselves. Each pull
request of the repository then gets a running copy of the app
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

When the recipe has data that previews share, the worker makes one `SharedSet` for
each version of the schema, with a workflow of its own. It holds the databases and the
other stores, and the workloads that set them up. The worker deletes it when no preview
has used it for a while
([Data that previews share](pull-request-previews.md#data-that-previews-share)).

| What the worker may do | Where |
| --- | --- |
| Find the sources | the whole cluster |
| Make and delete `Preview`, `SharedSet` and `Workload` objects, and those of the databases, caches, buckets, search indexes and models that a recipe names, and write the status of a `Preview`, of a `SharedSet` and of a source | each project under `previews: projects` |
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

## Let owners connect repositories

An owner of a project can then connect a repository in the console or with `kubectl`,
with no change in Git
([Connect your repository](pull-request-previews.md#connect-your-repository)).
`capabilities-repositories` makes the `PreviewSource` once its checks pass.

1. **Set the App's addresses** in its settings at GitHub: the callback URL
   `https://repositories.<ingress domain>/github/callback`, and the setup URL
   `https://repositories.<ingress domain>/github/installed`, with **Redirect on
   update**.
2. **Make a client secret** of the App, and put it in the management namespace in the
   Secret `<app>-github-oauth`, with the key `client-secret`.
3. **Pin the program** (`capabilities.repositories` in `holos/pins/<cluster>.cue`).
4. **Set the limits** in `holos/clusters.cue`:

   ```cue
   capabilities: previews: connect: {
   	clientID: "<the App's client ID>"
   	owners: example: {
   		imagePrefixes: ["ghcr.io/example/"]
   		hosts: ["api.example.com"]
   	}
   	repositories: 3
   	previews:     5
   	sharedSets:   3
   }
   ```

| Field | What it holds |
| --- | --- |
| `owners` | the organizations and accounts of GitHub whose repositories may be connected, with what a recipe there may name. Take one out, and its repositories are disconnected |
| `repositories` | the most repositories of one project |
| `previews`, `sharedSets` | the most of all repositories of one project together |
| `label` | the label that gives a preview to a pull request of someone who may not push, `preview` unless set |

**What it checks**, on each look and every ten minutes after that:

- The person who signed in administers the repository at GitHub.
- The App is installed on the repository, whose number at GitHub is still the same.
- The owner is on the list, the project may use previews and workloads, and no limit is
  passed.
- No other project has the repository.

**A request with `previews: 0`** connects a repository for Argo CD alone
([Keep a project's resources in git](project-git.md)). It has no limit of previews, needs
no `workloads`, and more than one project may have the repository so. For it,
`projectRepositories` is the list that counts, and not `owners`.

**What a person in a project cannot do**: write the status, which holds who signed in, or
a `PreviewSource`. Only an owner of the project may write a `PreviewRepository`.

The program holds the App's private key, in a namespace of its own. Each connected
repository has a token of its own, which reaches that repository alone and lives one
hour, in the Secret `capabilities-repository-tokens` in the worker's namespace.

It does not look again whether the person who signed in is still an owner of the
project. A repository stays connected when they leave the project, as other objects
that they made do. When they no longer administer it at GitHub, the access is lost.

To see each request:

```bash
kubectl get previewrepositories.capabilities.holos.run -A
```

## Connect a repository in Git

1. **Install the App on the repository.** All repositories have one owner, since a
   token is of one installation.
2. **Offer the project both capabilities**, `pull-request-previews` and `workloads`
   (`projects`, under `offered`), and those of the stores that its recipe names, such as
   `databases`. The project must be claimed in Git, since only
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
   		previews:   3
   		sharedSets: 2
   		sharedIdle: "1h"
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
| `limits.sharedSets` | the most sets of shared data at one time, 0 unless set, so a recipe with a `shared` part is refused. The schema of the base branch needs one, and so does each open pull request with a migration. A set that is being deleted counts until it is gone |
| `limits.sharedIdle` | how long a set stays that no preview uses, `1h` unless set. A longer time starts the next preview sooner, and a database does not sleep meanwhile |
| `limits.imagePrefixes`, `limits.hosts` | what a recipe may name. The limits of the cluster hold too, and are never widened |

A pull request of a fork never gets a preview, whoever opened it.

## Take it away

**First the source, then the project.** Take the source out and leave its project's
entry, such as `"my-project": {}`. The worker removes the previews within a few
minutes. Then take out the entry, which is the worker's right in the project. In
the other order the `Preview` objects cannot be deleted.

To stop a single preview, close the pull request or take its label off. A `Preview`
that someone deletes while its pull request is open is made again. So is a `SharedSet`
that a preview uses, with new data.

## When it does not work

| What you see | Look at |
| --- | --- |
| No comment and no `Preview` | the status of the `PreviewSource`. If it is `Ready`, the pull request is not eligible, or is for another branch |
| The source says that it has no token | `kubectl -n <management namespace> get githubaccesstoken,externalsecret`, and the App's Secret |
| `NotEligible`, and the author may push | the App must be installed on the repository |
| `Failed`, `StepFailed` | the message of the `Preview` says which step. The worker tries again each minute |
| `Failed`, `WorkloadFailed` | the message names the workload. Then read its log |
| A `SharedSet` that is `Failed` | its message, and the log of the workload that it names. It tries three times, and starts again with a newer commit or when you delete it |
| A `SharedSet` that does not change | its workflow, `shared-set/<project>/<name>`. You may terminate it, as that of a `Preview` |
| A `Preview` that does not change | its workflow, `preview/<project>/<name>`, in the Temporal namespace of the worker. You may terminate it. The worker starts it again within half an hour, or at the next change |
