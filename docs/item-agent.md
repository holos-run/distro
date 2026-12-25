---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# An agent that works items

This page is an example of an agent in a project: a Claude agent that works the
items of a Planboard project as pull requests on one GitHub repository, for one
developer. It is plain kagent objects in the project's own namespace, and nothing
generates them. The files are in [`examples/item-agent/`](../examples/item-agent/),
as the project `tax-assistant` on marina has them.

| File | Objects | Who applies it |
| --- | --- | --- |
| `github-token.yaml` | the project's GitHub token, minted from a GitHub App | a person who may write External Secrets objects in the project |
| `platform.yaml` | two `EgressPolicy` objects, a `Role` with its binding, and a `Harness` | a platform engineer |
| `agent.yaml` | a `ModelConfig` and an `Agent` | an editor or an owner of the project |

A person of the project may read a `Harness` and an `EgressPolicy`, and not write
one: the first says which program runs, and the second says where a Secret of the
project goes. So those are the platform engineer's.

## What the project needs first

- The capability `agents` ([Agents in a project](project-agents.md)), or `kagent: true`
  in the claim. It gives the project the worker pool `agents`, which the `Harness`
  names.
- The capability `model-access`, with the model that the `ModelConfig` names in the
  project's list (`models` in the cluster's entry of `holos/clusters.cue`).
- Snapshots under the project's own prefix, `s3://substrate/<project>/`, which the
  `Harness` names.

## The GitHub token

The Secret `claude-github` holds one token under two keys: `authorization`, the
base64 of `x-access-token:<token>`, which git sends as Basic, and `token`, which gh
sends as a bearer token. kagent puts it on the agent's requests at Substrate's egress
gateway, so the value does not enter the sandbox. Make the Secret first: kagent fails
an `EgressPolicy` whose Secret is not there.

A personal token that expires works for a try:

```bash
kubectl -n <project> create secret generic claude-github \
  --from-literal=authorization="$(printf 'x-access-token:%s' "$GH_TOKEN" | base64 -w0)" \
  --from-literal=token="$GH_TOKEN"
```

To keep it fresh, install a GitHub App of your own on the repository and on the
planning root, put its private key in the Secret `github-app`, and apply
`github-token.yaml` with your App's IDs. The people of the project who read Secrets can
read that key. The token reaches only the repositories you name there, with the
permissions you name.

## Change the files for your project

| Value | Where |
| --- | --- |
| The repository, its base branch and the developer | `REPO`, `BASE_BRANCH` and `DEVELOPER` of the `Harness` |
| `stop` after one item, or `continue` | `ITEM_RUN_MODE` |
| The planning root and its project; without them, the prompt of a run gives the item | the four `PLANBOARD_*` variables |
| The name and address of its commits | the four `GIT_AUTHOR_*` and `GIT_COMMITTER_*` variables |
| The snapshots' prefix | `snapshotPolicy.location` |
| The harness image, by digest (below) | `workload.image` |
| The model | `model` of the `ModelConfig` |
| The agent's name, `<project>/<agent>`, which the prompt has in it | `systemPrompt` of the `Agent` |

Give each developer a `Harness` and an `Agent` of their own. They can share the
`ModelConfig` and the two policies.

```bash
kubectl -n <project> apply -f examples/item-agent/platform.yaml
kubectl -n <project> apply -f examples/item-agent/agent.yaml
kubectl -n <project> wait agents.api.kagent.dev/priya-items --for=condition=Ready --timeout=10m
```

A claim's own manifests in Git may not hold the kinds of kagent, so these are applied
with `kubectl`.

## Start a run

Open kagent's page, `https://kagent.<ingress domain>`, as an owner or an editor of the
project. Choose the project's namespace and the agent, and give it an item: its slug
when the `Harness` names a planning root, or its slug, title and plan otherwise. In
`stop` mode the agent opens one pull request, marks the item blocked for the developer,
and stops.

## The model

The agent has no key. The model gateway knows it by the token that Substrate puts on
its requests (`actorJwt`), and the rules of `model-access` hold for it:

- Card, social security, IBAN and account numbers are masked in each prompt.
- Images, PDFs and the tools that the provider runs, such as its web search, are
  refused, until the platform team allows them for the project (`models.unread` in
  `holos/clusters.cue`). An agent that reads an image file gets an error, and its
  conversation then holds the image: start a new one.
- All agents and workloads of the project share its limits of requests and tokens for
  each minute. Over a limit the agent waits and tries again.

A conversation keeps the revision of the agent that it began with. After a change to the
agent, start a new one. [What a project uses](project-capabilities.md) has the details.

## The harness image

kagent's own Claude harness has git and not gh: with it, the agent pushes its branch and
gives the developer the link to open the pull request. `images/claude-harness/` holds a
Dockerfile of the same harness with gh 2.107.0, for linux/amd64. Build it with an empty
context, push it where the project's workers can pull it, and name it by digest:

```bash
docker buildx build --platform linux/amd64 -t <registry>/claude-harness:gh-2.107.0 \
  --push - < images/claude-harness/Dockerfile
```

Its base is the harness the cluster pins (`kagent.upstream.harnesses.claude`), and has to
move with it: an older harness cannot start under the controller.
