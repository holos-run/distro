---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# PR previews

This runbook is for a platform owner. It says what the PR previews
controller does, how it learns of pull requests, how it is configured, what
it needs from GitHub and from Keycloak, which pull requests it previews, and
what CI checks of it, and how it is deployed. The source is
[`images/pr-previews`](../images/pr-previews), a Go module of its own; the
component `pr-previews` deploys it on marina once its image is pinned
(Deploying, below).

## What it does

The controller turns each eligible open pull request on the Onyx fork,
holos-run/onyx-foss, to its base branch `holos`, into a preview stack through
the Holos API, and comments the preview's URL on the pull request. For each
pull request it:

1. Checks that the pull request is eligible (Eligibility, below). A pull
   request that is not gets no preview, and loses one it had.
2. Waits for the images of the head commit. The fork's Holos PR images
   workflow builds `ghcr.io/holos-run/onyx-app:sha-<head sha>` and
   `ghcr.io/holos-run/onyx-web:sha-<head sha>`, with the full 40-character
   SHA. The controller sends an anonymous manifest `HEAD` for each tag, and
   accepts an OCI index, a Docker manifest list or a single-platform
   manifest. Until both exist it looks again every 30 seconds. It pins
   each image to the digest the `HEAD` returned, as
   `ghcr.io/holos-run/onyx-app:sha-<head sha>@sha256:<digest>`, so the
   stack runs what was checked even if the tag is pushed again.
3. Makes the stack `projects/<project>/stacks/pr-<number>` with
   `CreateStack`, of the configured kind, on the configured layers. Its
   `image` is the onyx-app image, its `images` map each container to its
   image, and its labels are `pr`, `author`, `developer`, `head-sha` and
   `managed-by=pr-previews` (Labels, below). It does not wait on the
   operation `CreateStack` returns: it reads the stack again with
   `GetStack` every 15 seconds until the stack is ready and has a URI. An
   operation that comes back done with an error is retried with backoff,
   and an `ALREADY_EXISTS` answer, from a create whose first answer was
   lost, counts as made.
4. Comments the URI on the pull request once. The comment starts with the
   hidden marker `<!-- holos-pr-preview -->`, and the controller finds its
   own comment by the marker and by its author, the GitHub App's bot. When
   the head moves it updates the stack with `UpdateStack` and the mask
   `image,images,labels`, and edits the same comment once the new head is
   ready. A stack that fails gets a comment that says so; why it failed goes
   to the controller's log, not to the public pull request. The controller
   looks at a failed stack again every 3 minutes, and a failed stack holds
   its slot under the cap until it recovers, its head moves or its pull
   request closes.
5. Deletes the stack with `DeleteStack` when the pull request is merged or
   closed, and edits the comment to say so; a pull request that closes
   before it had a preview, such as one over the cap, gets a note that
   says that instead. The Holos API deletes what the stack owns. The
   resync also deletes every stack labelled `managed-by=pr-previews` whose
   pull request is no longer open, so a missed close is caught. It finds
   them by listing every stack of the project and reading the label
   itself, since the Holos API does not evaluate list filters yet. A
   `pr-<number>` stack without that label is never updated or deleted: the
   controller logs it and leaves it alone.
6. Caps the project's open previews, 3 by default. A pull request over the
   cap gets no stack, and a comment that says it is waiting, and is looked
   at again every 5 minutes; it gets its preview when another one is
   deleted. The count and the create are one step under a lock, so the
   workers cannot overrun the cap together. The lock is in the process:
   run one replica, since the controller has no leader election.

It never builds or runs a pull request's code. The fork's workflow builds
the images, and the platform runs them, behind its sign-in.

## The two modes

The controller learns of pull requests in one of two ways, with one
reconcile behind both. Both are tested, and neither is a fallback of the
other.

| Mode | `-mode` | How | When |
| --- | --- | --- | --- |
| Webhooks | `webhook`, the default | The GitHub App sends each `pull_request` event to `/webhook`. The controller checks it and queues the pull request's number. Every `-resync-interval`, 30 minutes by default, it also lists the fork's open pull requests and its own stacks, so a missed delivery is caught. | The cluster takes requests from GitHub. Previews start seconds after a push. |
| Polling | `poll` | Every `-poll-interval`, a minute by default, it lists the fork's open pull requests and its own stacks, and queues each. | The cluster takes no inbound requests. Previews start within a poll interval. |

To switch, change `-mode` (`PR_PREVIEWS_MODE`) and restart the controller.
Polling needs no webhook secret and no route to the controller; the webhook
on the GitHub App can stay, and its deliveries fail until it is pointed at a
controller again or made inactive.

Every reconcile reads the pull request from GitHub again, so a delivery only
says which pull request to look at. The queue is client-go's rate-limited
work queue, keyed by the pull request's number, so a burst of deliveries
for one pull request is one reconcile, and a failed reconcile is retried
with backoff. `-workers` reconcile at once, 3 by default.

Where the Holos API answers `UNIMPLEMENTED`, as a platform that does not
serve the StackService yet does, the controller logs one warning, puts the
pull request off for 10 minutes, and queues nothing from the resync or poll
until then.

### What the webhook refuses

The receiver reads at most 1 MiB of a delivery, then:

| Delivery | Answer |
| --- | --- |
| No `X-Hub-Signature-256`, or one that is not the HMAC-SHA256 of the raw body under the webhook secret (compared in constant time) | 401 |
| No `X-GitHub-Delivery` or `X-GitHub-Event` | 400 |
| A delivery ID it has seen (it remembers the last 10,000, in memory) | 200, ignored |
| Any event but `pull_request`, `ping` included | 200, ignored |
| A `pull_request` event of another repository | 403 |
| A `pull_request` event of the fork | 202, the number queued |

The secret is read from its file for every delivery, so a rotated secret
takes effect without a restart. Remembering delivery IDs saves the work of
GitHub's redeliveries; it is not protection from a replay, since the ID is
a header outside the signature. The protection is that a delivery does
nothing but queue a pull request's number, and the reconcile reads the pull
request from GitHub, so a replayed delivery costs one reconcile. A restart
forgets the IDs.

## Eligibility

A pull request is previewed only if both hold:

- Its head is a branch of the fork itself, and its base is `-base-branch`.
  A pull request from any other repository is never previewed, whatever its
  author or labels.
- One of:
  - its author is one of `-authors`, such as the agent's GitHub App bot,
    `<agent app>[bot]`;
  - its author's `permission` on the fork, by GitHub's collaborator
    permission API, is `write` or `admin`; GitHub reports `maintain` as
    `write`, and `triage` as `read`;
  - it carries the label `-label`, `preview` by default. Adding a label
    takes triage on the fork, so a maintainer adds it.

A pull request that stops being eligible, such as one whose label is
removed, loses its preview. The controller logs why it skipped a pull
request.

## Labels

The Holos API takes labels by Kubernetes rules: at most 63 letters, digits,
`-`, `_` and `.`, starting and ending with a letter or digit. The controller
replaces any other character with `-`, cuts the value to 63 characters, and
leaves out a label that ends up empty.

| Label | Value |
| --- | --- |
| `pr` | the pull request's number |
| `author` | the author's login, `holos-agent[bot]` as `holos-agent-bot` |
| `developer` | the name on a line `Developer: <name>` in the pull request's body, if there is one, `Ada Lovelace` as `Ada-Lovelace` |
| `head-sha` | the head commit's full SHA, 40 characters |
| `managed-by` | `pr-previews`, which marks the stacks the controller made, counts and resyncs |

## Configuration

Every flag falls back to an environment variable, `PR_PREVIEWS_` and the
flag's name in capitals with `_` for `-`: `-api-url` is
`PR_PREVIEWS_API_URL`. A flag given on the command line wins. The secrets
are files, never flags or variables' values.

| Flag | Default | What |
| --- | --- | --- |
| `-mode` | `webhook` | `webhook` or `poll` |
| `-listen` | `:8080` | the address of `/webhook`, `/healthz` and `/readyz` |
| `-poll-interval` | `1m` | how often poll mode lists |
| `-resync-interval` | `30m` | how often webhook mode lists |
| `-workers` | `3` | reconciles at once |
| `-repository` | `holos-run/onyx-foss` | the fork |
| `-base-branch` | `holos` | the base branch of a previewed pull request |
| `-authors` | none | logins previewed without a permission check, comma-separated |
| `-label` | `preview` | the label that previews any pull request of the fork |
| `-max-previews` | `3` | the most open previews |
| `-images` | `api=ghcr.io/holos-run/onyx-app,web=ghcr.io/holos-run/onyx-web` | `container=repository` pairs; each needs a `sha-<head sha>` tag |
| `-stack-image` | `api` | the container of `-images` whose image is the stack's `image` |
| `-api-url` | required | the Holos API's base URL, `<holos api url>` |
| `-project` | required | the project ID of the previews |
| `-kind` | required | the stack kind's ID in the project |
| `-layers` | none | the layer IDs in the project, lowest first, comma-separated |
| `-token-url` | required | the token endpoint of the controller's client, `<keycloak issuer>/protocol/openid-connect/token` |
| `-client-id` | required | the controller's Keycloak client |
| `-client-secret-file` | required | the file holding the client's secret |
| `-scopes` | none | scopes to ask for, comma-separated |
| `-app-id` | required with `-private-key-file` | the GitHub App's ID |
| `-installation-id` | required with `-private-key-file` | the App's installation ID on the fork |
| `-private-key-file` | this or `-github-token-file` | the file holding the App's private key, PEM |
| `-github-token-file` | this or `-private-key-file` | the file holding an installation token of the App, read for every request |
| `-bot-login` | required with `-github-token-file` | the App's bot, `<slug>[bot]`, whose comments are the controller's own |
| `-webhook-secret-file` | required in webhook mode | the file holding the webhook's secret |

The controller acts on GitHub in one of two ways. With `-app-id`,
`-installation-id` and `-private-key-file` it mints the installation's
tokens itself. With `-github-token-file` something else mints them and
writes the current one to the file, which the controller reads for every
request, so a refreshed token takes effect with no restart; an
installation token cannot read the App's own slug, so `-bot-login` names
its bot. Give one or the other, not both.

The client secret and the App's private key are read once, at start, so
rotating either takes a restart; the webhook secret and the token file do
not (What the webhook refuses, above).

`/healthz` answers 200 while the process runs. `/readyz` answers 200 once
the workers run, and 503 from the moment it is told to stop. On `SIGTERM`
it stops taking deliveries, cancels the reconciles in flight, which are
safe to repeat, and exits. It logs with `log/slog`, as text, to standard error.

The Holos API's certificate must chain to a root the process trusts. On a
platform with a private root, mount the root and point `SSL_CERT_FILE` or
`SSL_CERT_DIR` at it.

## The GitHub App

The controller acts on GitHub as a GitHub App installed on the fork alone,
so its installation token reaches only the fork.

| Permission | Level | For |
| --- | --- | --- |
| Pull requests | Read and write | reading pull requests, and commenting on them |
| Issues | Read and write | the comment endpoints, which GitHub serves under issues |
| Metadata | Read | the collaborator permission API; every App has it |

The App subscribes to the **Pull request** event. In webhook mode set its
webhook URL to `<controller route>/webhook`, content type
`application/json`, and a random secret, which is the file
`-webhook-secret-file` names. In poll mode the App needs no webhook.

At start the controller reads the App's own slug with the App's JWT, and
takes `<slug>[bot]` as the author of its own comments; with
`-github-token-file` it takes `-bot-login` instead. A comment with the
marker by anyone else is left alone.

## The Keycloak client

The controller signs in to the Holos API as its own Keycloak client, with
the client credentials grant: a confidential client with service accounts
enabled and the standard and direct flows off. The access token must carry
the audience `holos-api`: give the client an audience mapper that adds
`holos-api` to `aud`, or a client scope with one, added to the client as a
default scope or named in `-scopes`. The service account needs the Holos
API's role to create, update, list and delete stacks in the previews'
project, and nothing else. The token is attached as a Bearer token to every
call, and refreshed before it expires.

## CI

The PR previews job in [`.github/workflows/ci.yaml`](../.github/workflows/ci.yaml)
runs in `images/pr-previews`, as the render worker's job does for its
module: `go mod tidy -diff`, `go build`, `go vet` and `go test -race`. The Go
job's `gofmt` covers the module too. The tests need no network: they run
the webhook's signature, missing-signature, other-repository and replay
checks, the eligibility rules, the `Developer:` line, image readiness
against an in-process registry, and the reconcile against a fake GitHub
and a fake Holos API (the StackService handler from `github.com/holos-run/api`
over an in-memory store): the stack made on open, updated when the head
moves, the comment made then edited, the stack deleted on close, the
resync's orphans deleted, the cap, with concurrent creates, failed and
already-existing creates, `UNIMPLEMENTED`, stacks the controller did not
make, paging of GitHub's lists and of `ListStacks`, and poll mode finding
and previewing pull requests; and the token file's transport, which reads
the file for every request and refuses to send one with an empty file.

The Render job's rendertest step runs `TestPRPreviewsRender`
(`holos/rendertest/pr_previews_test.go`), which renders the component in a
copy of the module with marina's pin set: the flags of the one replica in
poll mode, its security context, no route, the NetworkPolicy, the client's
audience and email claim, the editor group membership, and the token's
generator and copy. With the pin and an empty stack kind, the render must
fail with the component's sentence. `cmd/publish-images` has its own tests of
the version and of the source check.

## Deploying

The component `pr-previews` (`holos/components/pr-previews.cue` and
`holos/components/pr-previews/`) runs the controller on marina. It renders
only on a cluster that sets the pin `pins.prPreviews` (`version` and
`digest`) in `holos/pins/<cluster>.cue`: marina names the component in
`holos/clusters.cue` exactly where the pin is set, and `cue vet` refuses a
cluster that names it without the pin, or the other way round. Until then
nothing of it renders, its token generator and its Keycloak client
included.

What it renders:

- The namespace `pr-previews`, outside the mesh, at the Pod Security level
  `restricted`.
- One Deployment of one replica, `Recreate`, as 65532 with a read-only root
  file system, no privilege and every capability dropped, no
  ServiceAccount token, in **poll mode**: marina takes no requests from
  GitHub, so there is no route, no Service and no webhook secret. Its flags
  are in `PRPreviews.flags`: the fork `holos-run/onyx-foss` and its base
  branch `holos`, the authors `holos-lifecycle-demo[bot]`, the label
  `preview`, a cap of 3, the images `api=ghcr.io/holos-run/onyx-app` and
  `web=ghcr.io/holos-run/onyx-web` with `api` the stack's own, the Holos
  API's URL on marina, the project `tax-assistant`, and the stack kind and
  layers. It trusts the platform's private root through `SSL_CERT_DIR`.
- A NetworkPolicy that admits nothing and lets it reach the cluster's DNS,
  the ingress Gateway on 443, through which it reaches Keycloak and the
  Holos API at their names, and the internet on 443, for `api.github.com`
  and `ghcr.io`, and no private address.
- The Keycloak client `pr-previews` (Keycloak client, below), and its
  rights in the Holos API (Editor rights, below).
- The GitHub token (GitHub token, below).

The stack kind and its layers are `PRPreviews.stacks.kind` and
`PRPreviews.stacks.layers`, IDs in the project, as `-kind` and `-layers`
take them: the platform kind `onyx-app`, which holos-api serves on marina,
and the layers `data-r1`, of the kind `onyx-data`, and `workers-r1`, of the
kind `onyx-workers`, lowest first, which are made in `tax-assistant`
through the Holos API for one schema revision of the fork. A new revision
gets new layers, and a pull request moves `layers` to them. A cluster that
sets the pin fails the render with a sentence if either is empty. The
onyx-workers layer and the onyx-app stacks are given the Anthropic key,
so marina lists `tax-assistant` among the projects that may have it
(`providers.holosAPI.credentials` in `holos/clusters.cue`).

### Keycloak client

The client `pr-previews`, in the namespace `pr-previews`, is confidential
with a service account, standard flow off and full scope off, and adds the
audience `holos-api`. holos-controller delivers its secret to the Secret
`pr-previews-oidc`, key `client-secret`, which the controller mounts.

holos-api on marina takes the user name from the `email` claim
(`--oidc-username-claim`), and a service account user has no email. So the
client writes the claim from the user attribute `holos-api-username`, which
the service account user takes from its own group, `/platform/pr-previews`,
where a GroupAttribute sets it to `pr-previews@<site email domain>`, an
address that names no person. holos-api then sees the user
`oidc:pr-previews@<site email domain>`.

The client's tokens carry the audience `holos-api` alone, so they are a
credential for the Holos API and nothing else: the Kubernetes API server
does not take them, and the claim's Kubernetes `edit` binding, which the
editor group also holds, is of no use to the controller.

### Editor rights

A claim's editor gets the Holos API's editor role in the claim's namespace
by membership in the claim's editor group: the claim's RoleBinding
`<claim>-editors-holos-api` binds the group to `holos-api-editor`, and
holos-api's access review sees the group in the token's `groups` claim.
The controller gets its rights the same way: a GroupMembership
`tax-assistant-roles-editor-pr-previews` in `tax-assistant`, beside the
claim's own, adds the client's service account user to
`/projects/tax-assistant/roles/editor` (holos-controller's
`serviceAccountMembers`, which a ReferenceGrant in `pr-previews` allows). No
RoleBinding names the controller. The claim opts in to the Holos API's
stacks (`holosAPI: true` in `holos/projects/tax-assistant.cue`).

The Holos API has no role for stacks alone, so the controller holds all of
an editor's rights in the API in `tax-assistant`: it may make, change and
delete layers, stacks, buckets, Postgres and Valkey instances there, not
only the stacks it uses.

### GitHub token

The controller acts as the item agent's GitHub App, `holos-lifecycle-demo`,
with `-github-token-file`. The App's Secret is `item-agent-github-app` in
the platform's management namespace, with the keys `appId`,
`installationId` and `privateKey`: the Secret the item agent (branch
`item-agent`, not merged yet) is designed to read, so that one Secret would
serve both.
A GithubAccessToken generator there, `pr-previews-github-token`, mints a
token of `onyx-foss` alone, with pull requests and issues write and
metadata read, the permissions of The GitHub App, above, every 30 minutes, into the Secret of the same
name; a scoped store copies it into `pr-previews` as `pr-previews-github`,
key `token`, every 5 minutes, which the controller mounts and reads for
every request. A token lives an hour. The private key never leaves the
management namespace.

### Order

1. Make the App's Secret `item-agent-github-app` in the management
   namespace, through the Secrets Manager, with `appId`, `installationId`
   and `privateKey`, if the item agent has not already. The App must be
   installed on `holos-run/onyx-foss` with the permissions above.
2. Publish the image from `main`, with the version
   `images/pr-previews/VERSION` says (`docs/forks.md`, Images):

   ```sh
   gh workflow run publish-images.yaml --repo holos-run/distro --ref main \
     -f pr_previews_version=0.2.0
   ```

   After the first run, make the package `pr-previews` public, as
   `docs/forks.md`, Package visibility, once, says.
3. Make the layers `data-r1` and `workers-r1` in `tax-assistant` through
   the Holos API, if they are not there, or set `PRPreviews.stacks.layers`
   to the ones that are.
4. Set the pin, `prPreviews: {version: "0.2.0", digest: "sha256:..."}` in
   `holos/pins/marina.cue`, with the digest from the run's summary.
5. Render (`holos/README.md`, Render), and check `holos/deploy/clusters/marina/components/pr-previews/`.
6. Merge. Argo CD syncs the component; the controller is ready once the
   Client is Ready and the first token is copied.

## Not done yet

- The image is not published yet: the Publish images workflow builds it
  (`-pr-previews-version`), and no run has.
- marina pins no image, so the component renders nothing there yet
  (Deploying, above).
