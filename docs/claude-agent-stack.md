---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Claude agent stacks

This page is for a product engineer who wants a Claude agent in their own
project: one that works the items of a Planboard project as pull requests on a
GitHub repository, for one developer. It says what the platform gives, the
Secrets you make, how to compose the agent with the Holos API, how to start a
run, and how another stack reaches the agent.

The Holos API composes and kagent runs. You make two layers and a stack
through the Holos API; the platform's KRO definitions turn each into kagent's
objects in your project's namespace; kagent runs the agent in a Substrate
sandbox. Nothing here is installed by the platform team for you: you make
every part in your own namespace.

## The three kinds

The platform's Kinds are in holos-api's namespace, so every project sees them
(`holos/components/holos-api/claude.cue`). Each is graph-backed: holos-api
runs no actor for it, and writes an instance of its graph kind in your
namespace, which KRO expands.

| Kind | Type, role | What its graph makes in your namespace | Parameters |
| --- | --- | --- | --- |
| `claude-tools` | layer, `tools` | a kagent ModelConfig that names the cluster's model gateway; EgressPolicies to `github.com` (git's Basic credential) and `api.github.com` (a bearer token); a Role and RoleBinding that let Substrate's credential provider get your GitHub Secret and nothing else | `model` (`claude-sonnet-5-5`), `githubSecret` (`claude-github`); `anthropicSecret` is not used any more |
| `claude-workspace` | layer, `workspace` | a kagent Harness: the Claude harness image with the repository, base branch, developer, run mode and planning root in its environment, on your claim's worker pool | `repository` (required, `owner/name`), `developer` (required), `baseBranch` (`main`), `mode` (`stop` or `continue`), `boardRepository`, `boardRef` (`main`), `boardRoot` (`.`), `boardProject`, `image` (kagent's Claude harness) |
| `claude-agent` | stack, role `agent` | a kagent Agent on the workspace's Harness with the tools' model and egress, and the item agent's prompt; its A2A front, a small nginx and a Service, which is the stack's endpoint | none |

Many agent stacks can share one tools layer. Give each developer a workspace
layer of their own. An agent stack lists its layers lowest first: the tools
layer, then the workspace layer.

The stack is Ready once kagent reports its Agent Ready and the A2A front runs.
Its endpoint is `http://<graph>-a2a.<project>.svc:80`. It gives no secret to
other stacks yet (Another stack that depends on the agent, below).

## Before you start

- Your claim opts in to the Holos API and to kagent, in
  `holos/projects/<claim>.cue`:

  ```cue
  holosAPI: true
  kagent:   true
  ```

  `kagent: true` has kagent's controller watch your namespace, its authorizer
  admit your claim's owners and editors to the agents there, Substrate's
  credential provider resolve your agents' Secrets there, and the platform
  render your claim's worker pool, of your claim's `runtime.sandboxClass`. On
  a cluster whose gVisor workers take more than half a node, such as marina,
  the claim takes `runtime: {name: "substrate", sandboxClass: "microvm"}`;
  the render refuses a gVisor claim there.
- The cluster pins `holosAPI.claude: true` (`holos/pins/<cluster>.cue`) on a
  holos-api image that serves graph-backed kinds, and takes kagent with its
  authorizer.
- The platform team lets your project use the models. In marina's entry of
  `holos/clusters.cue`, your project is in the `projects` of the capability
  `model-access`, and `models` names the model of your tools layer for it. The
  Claude harness calls no other one.
- You have the `holos` CLI with the `holos api` commands, and you are an
  editor or owner of the project.

## The model

You need no key. The cluster's model gateway has the key of the provider, and
knows your agent by the token that Substrate puts on each of its requests. The
rules of the capability `model-access` hold for the agent:

- Card, social security, IBAN and account numbers are masked in each prompt.
- Images, PDFs and the tools that the provider runs, such as its web search,
  are refused, until the platform team allows them for your project
  (`models.unread` in `holos/clusters.cue`). An agent that reads an image file
  gets an error, and its conversation then holds the image: start a new one.
- All the agents and workloads of your project share its limits of requests and
  tokens for each minute. Over a limit the agent waits and tries again.

A conversation keeps the revision of the agent that it began with. One from
before your tools layer named the gateway does not move to it, and its next
message fails: start a new conversation.

[What a project uses](project-capabilities.md) has the details, and how to write
a `ModelConfig` of your own.

## The Secret you make

Graph-backed kinds have no platform credentials: the GitHub token is your
project's. Make its Secret in your project's namespace before the tools layer,
since kagent fails an EgressPolicy whose Secret is not there. The value does not
enter the sandbox: kagent puts it on the agent's requests at Substrate's egress
gateway.

It has the token under two keys: `authorization`, the base64 of
`x-access-token:<token>`, which git sends as Basic, and `token`, which gh
sends as a bearer token. A personal token that expires works for a try:

```bash
kubectl -n <project> create secret generic claude-github \
  --from-literal=authorization="$(printf 'x-access-token:%s' "$GH_TOKEN" | base64 -w0)" \
  --from-literal=token="$GH_TOKEN"
```

To keep it fresh, mint it from a GitHub App of your own, installed on the
repository and the planning root, with External Secrets in your namespace.
Put the App's ID, its installation's ID and its private key in a Secret
`github-app` there, then apply:

```yaml
apiVersion: generators.external-secrets.io/v1alpha1
kind: GithubAccessToken
metadata:
  name: claude-github
  namespace: <project>
spec:
  appIDRef: {name: github-app, key: appId}
  installIDRef: {name: github-app, key: installationId}
  auth:
    privateKey:
      secretRef: {name: github-app, key: privateKey}
  repositories: [<repository>, <planning root repository>]
  permissions:
    contents: write
    pull_requests: write
    issues: write
    metadata: read
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: claude-github
  namespace: <project>
spec:
  # An installation token lives an hour.
  refreshInterval: 30m
  target:
    name: claude-github
    creationPolicy: Owner
    template:
      engineVersion: v2
      data:
        authorization: '{{ printf "x-access-token:%s" .token | b64enc }}'
        token: '{{ .token }}'
  dataFrom:
    - sourceRef:
        generatorRef:
          apiVersion: generators.external-secrets.io/v1alpha1
          kind: GithubAccessToken
          name: claude-github
```

`repositories` are names under the App's installation's owner. The App's
private key is in your namespace, which your claim's owners and editors can
read; the token reaches only the repositories you name, with the permissions
you name.

## Compose the agent with the holos CLI

Log in, and point the CLI at your project:

```bash
holos api login --server https://holos-api.<ingress domain>
holos api config set-context --project <project>
```

The tools layer, shared by your agents:

```bash
holos api create layer claude-tools --kind claude-tools --wait
```

A workspace for one developer. Leave the `board*` parameters out to give the
agent its item in the run's prompt:

```bash
holos api create layer priya-onyx --kind claude-workspace \
  --param repository=holos-run/onyx-foss \
  --param baseBranch=holos \
  --param developer=priya-raman \
  --param mode=stop \
  --param boardRepository=holos-run/onyx-demo-board \
  --param boardProject=Onyx_Demo_Changes \
  --wait
```

The agent, on both layers, lowest first:

```bash
holos api create stack priya-items --kind claude-agent \
  --layer claude-tools --layer priya-onyx --wait
holos api get stack priya-items -o yaml
```

A workspace takes an image of the Claude harness with gh, pinned by digest
(The harness image, below), as `--param image=<registry>/claude-harness@sha256:...`.

## Or with curl

The API serves ConnectRPC's JSON at `https://holos-api.<ingress domain>`.
`TOKEN` is an access token for the API, such as the one `holos api login`
keeps:

```bash
API=https://holos-api.<ingress domain>
P=projects/<project>
curl -sS "$API/holos.api.v1.LayerService/CreateLayer" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d "{\"parent\":\"$P\",\"layerId\":\"claude-tools\",\"layer\":{\"kind\":\"$P/kinds/claude-tools\"}}"
curl -sS "$API/holos.api.v1.LayerService/CreateLayer" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d "{\"parent\":\"$P\",\"layerId\":\"priya-onyx\",\"layer\":{\"kind\":\"$P/kinds/claude-workspace\",\"parameters\":{\"repository\":\"holos-run/onyx-foss\",\"baseBranch\":\"holos\",\"developer\":\"priya-raman\"}}}"
curl -sS "$API/holos.api.v1.StackService/CreateStack" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d "{\"parent\":\"$P\",\"stackId\":\"priya-items\",\"stack\":{\"kind\":\"$P/kinds/claude-agent\",\"layers\":[\"$P/layers/claude-tools\",\"$P/layers/priya-onyx\"]}}"
```

## What you see in your namespace

```bash
kubectl -n <project> get claudetoolsgraphs,claudeworkspacegraphs,claudeagentgraphs
kubectl -n <project> get modelconfigs,egresspolicies,harnesses,agents
```

Each graph's `INSTANCE` column is your layer's or stack's name, and its
children carry `api.holos.run/layer` or `api.holos.run/stack` with that name.
The kagent objects are named for the graph, `lg-<hash>` or `sg-<hash>`;
`status.agent` of a ClaudeAgentGraph names its Agent. Change or delete them
through the Holos API. The graph instances are written by holos-api alone,
and KRO puts its own children back as the definition renders them when they
drift. That does not hold the namespace: through kagent's UI or API, the
claim's owners and editors can still add Agents, Harnesses, ModelConfigs and
EgressPolicies of their own there, which reach only the Secrets they can
already read in the namespace.

## Start a run

Open kagent's UI, `https://kagent.<ingress domain>`, as an owner or editor of
the project, choose your namespace and the Agent of your stack, and give it an
item: its slug, when the workspace names a planning root, or its slug, title
and plan otherwise. In `stop` mode the agent opens one pull request, marks
the item blocked for the developer, and stops.

Over A2A, the stack's endpoint takes JSON-RPC at `/` and serves the agent's
card at `/.well-known/agent-card.json`, forwarded to kagent's gateway route of
the one Agent. kagent authenticates each request as it does the UI's, so a
caller brings a token kagent accepts: an ID token of your realm for kagent's
client, of a member of your claim's owner or editor group.

## Another stack that depends on the agent

Not yet. The agent's endpoint is a Service in your namespace, but kagent
accepts only a Keycloak ID token of a person, for kagent's client, and a
stack's actor has no such token: the stacks' gate strips `Authorization` on
the way in, and the platform gives an actor no identity kagent trusts. So the
`claude-agent` kind gives no secret to dependent stacks, and a stack that
depends on it would get no `AGENT_URL`. A dependent needs a kagent-accepted
token, a machine path to kagent's A2A gateway, which is future work.

## The harness image

The workspace runs kagent's own Claude harness by default, of the release the
cluster pins, which has git and not gh: the agent pushes its branch and gives
the developer the link to open the pull request. `images/claude-harness/`
holds a Dockerfile of the same harness with gh 2.107.0, for linux/amd64. Build
it with an empty context, push it where your project's workers can pull it,
and give it to the workspace by digest:

```bash
docker buildx build --platform linux/amd64 -t <registry>/claude-harness:gh-2.107.0 \
  --push - < images/claude-harness/Dockerfile
```

Its base is the harness the cluster pins (`kagent.upstream.harnesses.claude`),
and has to move with it: an older harness cannot start under the controller.
The platform does not publish it yet; publishing it with the distro's images
would let every project name one image.

## Limits

- kagent reconciles the objects only in a namespace it watches: a project
  whose claim does not take `kagent: true` gets a stack that never becomes
  Ready.
- One worker pool a claim, of its runtime's class, with one worker: every
  Claude agent of a claim runs on it.
- The credential provider may get the Secret that the tools layer names as
  `githubSecret`. An editor of the project can name any Secret of the project's
  namespace there, and so send its value to GitHub.
- A caller of the A2A endpoint needs a token kagent accepts, a person's ID
  token today; a stack's actor has none, so no stack can depend on the agent
  yet.
