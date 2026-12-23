---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# The Substrate, kagent, flyctl and onyx-foss forks

The distro builds Agent Substrate and kagent from forks in the holos-run
organization, not from the upstream repositories directly. The flyctl fork is
the CLI a person runs against machines-api, and the platform builds nothing
from it. The onyx-foss fork is the demo stack that fly deploys onto
machines-api, and the platform builds nothing from it either. A fork gives the
distro a place to carry a change upstream has not taken yet, and a commit it controls
for every pin.

| Fork | Upstream |
| --- | --- |
| [holos-run/substrate](https://github.com/holos-run/substrate) | [agent-substrate/substrate](https://github.com/agent-substrate/substrate) |
| [holos-run/kagent](https://github.com/holos-run/kagent) | [kagent-dev/kagent](https://github.com/kagent-dev/kagent) |
| [holos-run/flyctl](https://github.com/holos-run/flyctl) | [superfly/flyctl](https://github.com/superfly/flyctl) |
| [holos-run/onyx-foss](https://github.com/holos-run/onyx-foss) | [onyx-dot-app/onyx-foss](https://github.com/onyx-dot-app/onyx-foss) |

The forks are public, since a fork of a public repository cannot be private.

## Pins

| Fork | Branch | Commit |
| --- | --- | --- |
| holos-run/substrate | `holos-2026-12-17` | `b3b3685255cd5e21a1fb66bddf92d342d2fa40e0` |
| holos-run/kagent | `holos-2026-12-23` | `30aa55b2ec48cb638e64e251e4a7aac73ed9c441` |
| holos-run/kagent | `holos-2026-12-16` | `921425039b5798562204f46aff2b604a3fd4ab7e` |
| holos-run/kagent | `holos-2026-11-25` | `c1dbae1b45eefc7d9f8872e660bc5eec6612f09f` |
| holos-run/flyctl | `holos-2026-12-09`, and `holos` | `0ada45179918cfe14513be3deb41046d738fb397` |
| holos-run/onyx-foss | `holos` | `34bc14633795d55003027362b458554b7c81a477` |

kagent has three rows because a kagent bump moves one cluster at a time:
marina pins `30aa55b2` on `holos-2026-12-23`, every other cluster pins
`92142503` on `holos-2026-12-16`, and `c1dbae1b` on
`holos-2026-11-25` was cartography's, the last cluster on it, which was
destroyed on 2026-12-09, so no cluster pins it now.

No cluster pins flyctl or onyx-foss. The flyctl row names the commit a person
builds the demo's `fly` from, and the onyx-foss row the branch a person deploys
the demo's Onyx from, as What each fork carries says.

The Substrate pin is upstream's release v1.1.0, `16a64bfc`, of 2026-12-15, on
its `release-1.1` branch, with the three commits below. v1.1.0 is release
candidate 2 and gVisor 20261207.3, whose security fixes disable the older gVisor
versions. The last pin's base was upstream's v1.1.0-rc.2, `0442f697`, the one
before it v1.1.0-rc.1, `9b84e8b4`, and the one before that upstream `main` at
`e54c359a`. The platform vendors the install
tree and the few source files it reads from that commit into
`holos/vendor/substrate/<commit>/`, which `go generate ./...` writes
(`cmd/vendor-substrate`).

Each cluster pins its commits in `pins.substrate` and `pins.kagent` of
`holos/pins/<cluster>.cue`. Each cluster renders Substrate from the tree of its
own pin: `go generate ./...` writes one tree for each commit a cluster pins and
removes the tree of a commit no cluster pins, and the substrate component reads
one input per pinned commit,
`holos/components/substrate/upstream/<commit>/kustomization.yaml`. A pull
request that moves one cluster's `pins.substrate` moves that cluster alone. The
render fails when a cluster's pin has no tree.

kagent's replace is on the Substrate pin, `b3b36852`, at `30aa55b2`:
upstream kagent v1.1.0 moved to Kubernetes v0.38.0-beta.0 and Substrate
v1.1.0, so the two forks build from one tree again. At `92142503` and
`c1dbae1b` it stays on `e54c359a`, the newest commit of Substrate's `main`
that kagent v1.0.2 builds against; the next one, `17fbd12f` (upstream
#4053), moves Substrate to Kubernetes v0.38.0-beta.0, which v1.0.2's
controller-runtime, apiextensions-apiserver and gateway-api do not compile
against. Read the changes to `api/ateapi/v1` on each Substrate bump all the
same: the two must stay compatible on the wire.

The kagent pin is the commit kagent's images are built from. marina's,
`30aa55b2` on `holos-2026-12-23`, is upstream's tag v1.1.0,
`52af2d351378f31570495346cd49a83cef4221d7`, with the commits described below.
Every other cluster's, `92142503` on `holos-2026-12-16`, is upstream's tag
v1.0.2, `f718be28e078327d30153460bdda8457232daa05`, with its commits.
cartography's, `c1dbae1b` on `holos-2026-11-25`, was upstream's tag v1.0.1,
`558e3d761d8ed2b0d23bfef1867a9d1915210121`, with the replace commit alone. Each
is cut from a tag rather than the upstream head: the tag is what upstream
released and tested, against kagent-dev's Substrate. The pairing with
this Substrate pin is the distro's own, which upstream does not test.

v1.0.2's four backports change kagent's Python packages, the UI's nginx, and
the chart, which gains `ui.enabled`. None changes the CRDs, the Go harness
images or `setup.sql`, so every cluster keeps v1.0.1's harness and sandbox guest
images (`pins.kagent.upstream`).

v1.1.0 changes the harnesses, the runtime protocol (`task_store.proto`,
`config.proto`) and the CRDs, and adds migrations 4 to 7, which leave the
initial migration and `setup.sql` as they were. So a cluster on `30aa55b2`
takes v1.1.0's harness and sandbox guest images in `pins.kagent.upstream`, and
the kagent-tools 0.3.2 the chart bundles in `pins.kagent.tools`. A v1.0.2
controller accepts a schema migrated past its own, so a cluster goes back by
its pin.

A pin is always a full commit SHA in a fork, never a tag or a branch name. A
branch moves and a tag can be moved, so neither says what was built.

## What each fork carries

The Substrate fork carries three commits on top of upstream's v1.1.0-rc.2, on
`holos-2026-12-10`. It is the place for a patch Substrate needs, such as a
`certificates.k8s.io/v1beta1` fallback or an optional credential provider
mount, and the branch a pull request to upstream starts from.

- **A DurableDir has a size.** `a91d26ce`. `DurableDirVolumeSource` gets `size_bytes`.
  On gVisor, each DurableDir is a tmpfs inside the sandbox, which runsc sizes
  at half the node's memory when the mount names no size. The commit passes
  `size=` in the volume's `dev.gvisor.spec.mount.<name>.options` annotation:
  `size_bytes`, or an even share of the template's memory limit across its
  DurableDirs when it is 0. ateapi refuses a template whose DurableDirs
  together are larger than its memory limit, and a repoint that would shrink
  a DurableDir with no size by lowering the memory limit. A write past the
  size fails with ENOSPC inside the actor. MicroVM keeps its DurableDirs on
  the host disk and does not apply it. The same change is proposed upstream;
  the fork drops the commit once upstream takes it. runsc compares the
  annotation on a MEMORY restore (`restore-spec-validation`, enforce by
  default), so it refuses to restore a gVisor actor with a DurableDir from a
  MEMORY snapshot taken before the bump.

  machines-api writes the sizes from the Machine's memory and `[mounts]`'
  `initial_size` from v0.31.0 on. A cluster takes v0.31.0 or later only
  together with this commit: on
  `e54c359a` the sizes are ignored, and the release's `mount-memory` finding
  says something that is not true there.

  The gVisor worker pods keep no memory limit, as a second fence around the
  sandboxes. A limit would cover them, since each sandbox's cgroup is a child
  of the worker container's (`cgroup.Delegate` in the fork; on marina the
  container's cgroup holds the `worker` leaf, and runsc puts a leaf per
  sandbox beside it). But it would be the wrong fence:

  - The kubelet sets `memory.oom.group` to 1 on the worker container (read on
    marina's kubelet 1.37), so an overrun kills the worker and every actor on
    it, not the one that overran.
  - The worker reports its `limits.memory`, less its reserve, as its
    capacity, through the downward API. Without a limit it reports its whole
    node. The platform pool and every claim's copy of it run on the same
    general nodes with no anti-affinity, and two of the platform pool's three
    workers share marina-general-3 today, so a limit has to be sized per node, and it lowers the capacity
    the scheduler books actors against.
  - The scheduler books an actor's memory limit, and its DurableDirs hold up
    to that much again. A limit equal to the capacity would be overrun by
    design, so it needs headroom of twice the booked memory, and then it
    bounds nothing tighter than the per-actor sizes already do.

- **Egress sets a header.** `3cf0b799`, on top of `a91d26ce`.
  `HttpRuleEffects` gets `set_headers`, beside `replace_headers`, with the
  same `CredentialHeader` entries: an `actor_jwt` or a `credential_uri`. The
  egress gateway sets each one on every request its rule decides, whether or
  not the actor sent the header, and discards every value the actor sent for
  it, whatever its case. The request legs also drop headers spelled with
  underscores. `replace_headers` still only replaces a header the actor
  sends, and Onyx sends its own SigV4 and basic auth in `Authorization`, so
  the member's actor JWT needs a header of its own, `X-Holos-Actor`.

  ateapi refuses a header in both lists, `x-envoy-` headers, and headers that
  frame or route the request: `Host`, `Content-Length`, `Transfer-Encoding`,
  `Connection` and the other hop-by-hop headers. An `actor_jwt` in
  `set_headers` must name one of the rule's hostnames as its audience, bare
  or as an `https://` or `http://` URL, on a rule with no wildcard. It works
  on `http` and `https` rules, and only in the Envoy dataplane, which the
  distro runs; agentgateway ignores the field. A `tls_passthrough` rule has
  no effects.

  The JWT says a request came through the gateway under the member's policy.
  It does not say which process in the Machine sent it. An actor can still
  send `X-Holos-Actor` to a host whose rule does not set it, and the gateway
  forwards request trailers unchanged. So the app plane verifies the JWT's
  signature, audience and subject against the set, never trusts the
  header's presence, and never merges trailers into headers. The same
  change is proposed upstream; the fork drops the commit once upstream takes
  it, and carries it through each rebase until then.

  machines-api copies the proto from this commit, as `daccfce3` had it, from
  `v0.32.0` on. A cluster takes the two together. An older ateapi refuses a rule
  whose only effect is `set_headers`, and an older gateway ignores the field,
  so a member's requests would go out with whatever value the actor sent. An
  older machines-api's copy of the API reads the field as unknown and fails
  its credential check closed on any policy that has it. Rolling Substrate
  back while policies hold `set_headers` has the same effects, so remove
  those rules first.

- **The wakeup probe backs off.** `93bc4641`, on top of `3cf0b799`
  ([holos-run/substrate#1](https://github.com/holos-run/substrate/pull/1)).
  The worker polls a container's wakeup probe every millisecond, which finds
  a server the moment it binds its port. A server that answers, but not with
  200, such as nginx in front of an Onyx api that still boots, then took
  about 185 requests a second, each with two lines in its access log, inside
  the sandbox it shares with the api. While the server answers with another
  status, the wait between polls now doubles up to one second; a refused
  connection goes back to one millisecond. Nothing else changes, and nothing
  else in the platform depends on it. The fork drops the commit once
  upstream takes it.

The kagent fork carries two commits on top of upstream's v1.1.0 on
`holos-2026-12-23`, `2b12f19c` and `30aa55b2`: the replace and the authorizer.
Upstream v1.1.0 resolves Vite to 8.4, past the fix, so the Vite commit was
dropped at that rebase. `holos-2026-12-16` carries three on v1.0.2,
`92788cfa`, `a575bf7d` and `b5cc6d46`, the last merged in `92142503`
([holos-run/kagent#2](https://github.com/holos-run/kagent/pull/2)).
`holos-2026-11-25` carries the first alone, on v1.0.1, as `c1dbae1b`.

- **kagent builds against the Substrate fork.** Upstream kagent's `go/go.mod`
  replaces `go.ate.dev/substrate` with kagent-dev's own Substrate fork at a
  sync tag, `v1.0.0` at the pin. The commit points the replace at
  `github.com/holos-run/substrate` at the Substrate pin, so kagent's ate-api
  client and the Substrate it talks to come from one tree. It also moves one
  indirect module, `klauspost/compress`, to the version Substrate requires.
  kagent's Go code needs no change. kagent-dev's fork also carries patches of
  its own, such as `--actor-workflow-deadline` on ate-api-server and an
  insecure mode for local clusters. kagent's code uses none of them, and the
  distro runs without them.
- **The UI builds with Vite 8.3.8.** `a575bf7d`. The lockfile pinned Vite
  8.3.5, and 8.2.0 for vitest, whose dev server runs code for anyone who can
  reach it (CVE-2026-140097). Both resolve to 8.3.8, and package.json's floor
  rises so a new lockfile cannot go back. The UI image the platform runs is a
  production build, not the dev server; the commit keeps a build of the fork
  from carrying the fault.
- **The controller authorizes callers by group.** `b5cc6d46`. Upstream's
  controller lets every caller its proxy admits act in every namespace it
  watches, so on a cluster where two claims run agents, a member of one could
  chat with the other's agents and send its Secrets anywhere through a
  `ModelConfig` or an `EgressPolicy`: the planning board's
  `security-a-kagent-user-can-send-a-bound-claims-secrets-to`. With
  `--authorization-config` the controller reads a policy that grants
  namespaces to groups, and admin groups every namespace, narrows every list to
  the caller's namespaces, and reloads the file when it changes. A policy in
  `trusted-proxy` mode requires `--oidc-issuer` and `--oidc-audience`, and the
  controller then verifies the ID token oauth2-proxy forwards, signature,
  issuer, audience and expiry, against the issuer's keys, with
  `--oidc-ca-file` for a private root, instead of decoding it unverified. The
  chart passes the flags from `controller.authorization`. Without them nothing
  changes. The fork's `docs/architecture/group-namespace-authorization.md`
  says what each caller may do. A cluster turns it on with
  `pins.kagent.authorizer` ([holos/README.md](../holos/README.md), The agent).
  The fork carries it until upstream takes an authorizer of its own.

The flyctl fork carries eight commits on top of upstream `master` as of
2026-12-09, `6b82b844086af9a3b8f0d62046e28e21328c5a98`, 10 commits past the tag
v0.5.30. machines-api's tests pin a stock v0.5.19, so they do not cover this
base:

- **flyctl reads the app domain from `FLY_APP_DOMAIN`.** Upstream prints an
  app's host as `<app>.fly.dev` wherever it names one: the `Hostname:` line
  after `fly launch` creates an app, the Visit line of `fly launch` and
  `fly deploy`, `fly apps open`, and the `APP_FQDN` and `APP_URL` the launch
  scanners write. The commit reads the domain in one helper,
  `appconfig.AppHostname`, with `fly.dev` when the variable is unset or
  empty. `kubectl machines env` sets it to the cluster's app domain, such as
  `app.shipyard.bank.internal`, so the fork's `fly launch` prints the app's
  real URL. A stock flyctl ignores the variable and prints `fly.dev`, as
  before. The same change is proposed upstream; the fork drops the commit once
  upstream takes it.
- **fly chooses the kind of app on a Holos platform.** `fly apps create` and
  `fly launch` take `--kind`, `--param k=v` and `--root <app>`, sent as an
  optional `holos` object on `POST /apps`, which machines-api 0.25.0 reads
  against its AppKind records. fly.toml keeps them in a `[holos]` section,
  with a comment saying only the holos-run fly reads it, and `fly deploy`
  creates a missing app from it. `fly kinds list` and `fly kinds show <kind>`
  read the platform's kinds from `/v1/kinds`. The new code is in
  `internal/holos/`, `internal/command/kinds/`, `internal/appconfig/holos.go`
  and `internal/command/launch/holos.go`, with one-line hooks in upstream's
  files, so a rebase carries it easily. Nothing changes against Fly.io: the
  `holos` object is left out when unset, and `fly launch` asks for kinds only
  when a flag, a `[holos]` section, `FLY_FLAPS_BASE_URL` or
  `FLY_APP_DOMAIN` is present. Upstream has no use for it, so it stays in
  the fork.
- **fly status and fly apps list show kinds and sets.** machines-api 0.41.0
  adds an optional `holos` object to `GetApp` and `ListApps`: the app's
  kind, the root of the set it joined and, in `GetApp` of a root, its
  members. `fly status` shows them as Kind, Root and Members lines, each of
  the layer's own apps marked `(layer)`, and `fly apps list` as KIND and
  ROOT columns, with the same keys under `--json`. The code is in
  `internal/holos/apps.go`, with small hooks in
  `internal/command/status/machines.go` and `internal/command/apps/list.go`.
  Against Fly.io nothing changes: `fly status` makes its extra `GetApp` and
  `fly apps list` decodes `ListApps` itself, with flaps' retries, only when
  `FLY_FLAPS_BASE_URL` or `FLY_APP_DOMAIN` is set, and the lines, columns
  and keys appear only when the answer carries them. It stays in the fork.
- **fly kinds list selects kinds by label.** `--selector`, or `-l`, takes a
  Kubernetes label selector, such as `capability.holos.run/sets`, and the
  table gets a Capabilities column. It stays in the fork.
- **flyctl does not communicate with LaunchDarkly.** Upstream asks
  LaunchDarkly for Fly.io's feature flags when a command runs, polls it every
  30 seconds after that, and asks again when the agent builds a tunnel. Each
  request carries the organization's and the user's numeric ids. The commit
  leaves `evalURL` in `internal/launchdarkly/launchdarkly.go` empty, and
  `updateFeatureFlags`, which every client goes through, sends nothing while
  it is. Each flag then reads as the default its caller gives, as it does
  upstream when LaunchDarkly is unreachable. `TestNoCommunicationByDefault`
  fails if a rebase brings the URL back. It stays in the fork.
- **fly mpg takes a Holos token on a Holos platform.** Every `fly mpg`
  subcommand runs `requireMacaroonToken`, which refuses a token that is not a
  Fly.io macaroon, so a Holos token stopped every one before it called
  machines-api. The commit returns early from that check when
  `holos.OnHolosPlatform()` is true, as the fork's other Holos changes test,
  and refuses `fly mpg connect` and `fly mpg proxy` up front there, with a
  sentence to attach the cluster to an app instead, since both need a
  WireGuard network the platform does not offer. Against Fly.io the check is
  unchanged. The code is in `internal/command/mpg/holos.go`, with a three-line
  hook in `mpg.go` and one preparer added in `connect.go` and `proxy.go`.
  `TestHolosTokenListsClusters` runs `fly mpg list` with a JWT against a test
  server and fails if a rebase loses the hook. It is the first Holos change
  that refuses something rather than adds it: a Fly.io user who sets
  `FLY_FLAPS_BASE_URL` or `FLY_APP_DOMAIN` for another reason gets the
  connect and proxy refusal. It stays in the fork.
- Two small commits fix `fly kinds show`, which padded lines past the
  terminal, and use the Onyx kinds' current names in examples and tests.

The fork's `master` has no commits of its own. A rebase reads upstream's
`master` directly, so the fork's can be behind it. Build the fork as upstream's
release does:

```sh
git clone https://github.com/holos-run/flyctl  # checks out holos
cd flyctl
b=github.com/superfly/flyctl/internal/buildinfo
CGO_ENABLED=0 go build -tags production -o ~/.local/bin/fly \
  -ldflags "-X $b.buildVersion=0.5.30-holos.2 -X $b.commit=$(git rev-parse --short HEAD) -X $b.buildDate=$(git log -1 --format=%cI)" .
```

`fly version` then prints `v0.5.30-holos-2` and the fork's commit. The version
is the newest upstream tag the branch contains, and the number of the fork's
build on it.

The two trees' `api/` are no longer identical, as they were at the last pin.
Compared with kagent-dev's v1.0.0, the pin's adds two optional fields,
`WorkerAssignment.actor_execution_uid` and
`ReportActorCrashedRequest.execution_uid`, adds validation to a Tag's status,
which the server owns, and registers the Kubernetes types with apimachinery's
scheme builder in place of controller-runtime's, so the package exports
`AddToScheme` but no `SchemeBuilder`. kagent uses `AddToScheme` alone, sets
neither field and writes no Tag status. `pkg/client` and `pkg/postgressetup`,
the other packages kagent imports, are the same in both.

The fork used to carry the router dialers' mutual TLS as well. Upstream took
that change as `substrate.RouterTransport`, which both dialers use and which
verifies the router against `substrate.caFile` and reads the
`substrate.clientCertFile` pod certificate at each handshake, so the commit
was dropped at the 2026-11-06 rebase.

The replace commit leaves one thing stale. kagent's `Makefile` and
`go/Makefile` derive `SUBSTRATE_VERSION` from the `kagent-dev/substrate` line
in `go/go.mod`, which is gone, so a `make` build sets it empty. Only the CLI
reads it, as the default Substrate chart and worker image version for
`kagent install`, so a CLI built that way installs broken defaults. The
controller and UI images do not use it, and the distro deploys Substrate itself
rather than through `kagent install`.

### onyx-foss

The onyx-foss fork is the demo's stand-in for a customer's stack: Onyx, an AI
assistant on FastAPI, PostgreSQL, Valkey and OpenSearch, from the
`onyx-dot-app/onyx-foss` mirror, whose top-level `LICENSE` is MIT only. Its
`main` is upstream's mirror. `holos`, first pushed as `holos-2026-12-04`,
was cut from upstream `main` at `8ccd034b9413ee95d2769b7b0e3ecc86cbc4e13e`
and carries the fork's commits on top. It carries:

- **A compose and a fly.toml for fly**, in `deployment/fly/`: one for a
  preview that holds its own data (kind `onyx-standalone-v2`, Onyx Lite) and one
  for a preview that joins a persistence layer (kind `onyx-app`). They keep
  the limits flyctl and machines-api set: one service with `build`, nginx named
  `app` on port 80, upstreams on `127.0.0.1`, no files, healthchecks,
  `depends_on`, `user` or interpolation, and at most 32 env entries a
  container. `deployment/fly/README.md` counts the entries and lists the fly
  secrets each preview needs.
- **A workflow that builds two images**, `.github/workflows/holos-images.yml`,
  on a push to `holos` or a `holos-*` branch: `ghcr.io/holos-run/onyx-nginx`,
  nginx with Onyx's config rendered for `127.0.0.1`, and
  `ghcr.io/holos-run/onyx-model-server`, the model server with CPU torch and
  the default embedding model baked in. Each is tagged with the branch name and
  `sha-<long sha>`. machines-api copies both into the app's Quay organization.
- **`SKIP_SETUP_ONYX_ON_STARTUP`**, which stops the api server from running
  `setup_onyx` at start, so previews that share a persistence layer do not
  race on its writes. The default is unchanged.
- **PostgreSQL over direct TLS**, the only way an actor reaches it:
  psycopg2-binary 2.9.11, whose libpq 17 takes `sslnegotiation=direct`, and
  ALPN `postgresql` on the SSLContext asyncpg gets with `direct_tls`.
- **`DATABASE_URL` and `REDIS_URL`**, which `fly mpg attach`, `fly launch
  --db=mpg` and `fly redis` give an app, read in `backend/onyx/configs/`
  before the split settings. A URL with no TLS settings and a CA in
  `DATABASE_CA_PEM` (or the older `POSTGRES_CA_PEM`) gets `verify-full`, the
  CA written to a file and `sslnegotiation=direct`; `rediss://` with
  `REDIS_CA_PEM` verifies against that CA. machines-api sets the CAs when an
  app's secrets name a managed service.

**The web image.** Holos does not build or publish the web image. A deploy names
DanswerAI's `onyxdotapp/onyx-web-server` by digest, and machines-api copies it
into the customer's own Quay organization. That image is built from
`onyx-dot-app/onyx`, not from the mirror, and is labelled
`org.opencontainers.image.licenses=NOASSERTION`. It holds Enterprise Edition
code, whose features may not be used outside personal development or testing
without a contract with DanswerAI. The fork's files set no Enterprise switch
(`NEXT_PUBLIC_ENABLE_PAID_EE_FEATURES` or a license), and the backend built from
the fork has no Enterprise code. The pinned web image comes from the same
upstream commit as the branch's base. They still differ in what the mirror
strips and what the fork adds, and each rebase brings a new skew to check. If
DanswerAI asks, the fork strips the remaining Enterprise pieces from what it
ships.

**The workflow.** It runs on a push to `holos` or a `holos-*` branch. It also
takes a manual run, but its job runs only when the ref is one of those, so a
manual run from another branch builds nothing. The images have no attestations,
unlike the [Images](#images) of the other forks.

**Package visibility, once.** machines-api pulls `ghcr.io/holos-run/*`
anonymously. After the workflow first publishes `onyx-nginx` and
`onyx-model-server`, make each package public, as
[Package visibility, once](#package-visibility-once) describes.

**Upstream's workflows.** The fork keeps upstream's workflows unedited, so a
rebase stays clean, and disables every one except Holos images:

```sh
gh workflow list -R holos-run/onyx-foss --all --json name,state \
  -q '.[] | select(.name != "Holos images" and .state == "active") | .name' |
  while read -r name; do gh workflow disable -R holos-run/onyx-foss "$name"; done
```

A workflow that upstream adds arrives enabled. Run the same commands after each
rebase of `holos`, and check that `gh workflow list` shows only Holos images
active.

**Rebasing.** `holos` was first pushed, as `holos-2026-12-04`, before the
fork's ruleset existed. Upstream's commits are unsigned, so a rebase brings
unsigned commits, which the ruleset's signed-commit rule refuses, and moves
`holos` by force, which its force-push rule refuses. The ruleset has no
bypass actor, so pushing it needs an organization owner to add one, or to lift
those two rules, for the push alone, or the rules revisited for this fork.

A person deploys it with the fork's `fly`, from `backend/`, the build context.
On a cluster with the `onyx-standalone-v2` kind, the preview gets its
PostgreSQL as a Fly.io app does, from fly launch's Managed Postgres path:

```sh
git clone -b holos https://github.com/holos-run/onyx-foss
cd onyx-foss/backend
fly launch --kind onyx-standalone-v2 --db=mpg --ha=false --copy-config \
  --config ../deployment/fly/fly.standalone.toml --name <app>
```

Launch makes a Managed Postgres on the basic plan and sets `DATABASE_URL`;
machines-api attaches it at the deploy and sets `DATABASE_CA_PEM`, from which
the fork adds the TLS settings the URL lacks. The kind writes
`USER_AUTH_SECRET` and `WEB_DOMAIN`, and no `POSTGRES_*`, so none is set by
hand. A preview runs one Machine of 3 CPUs, the kind's cap and what the toml
asks for, so deploy with `--ha=false`: two Machines would both migrate the
app's one database. gutenberg-mcp and its egress to `gutendex.com` and
`www.gutenberg.org` are deferred: no image of it is in an allowed registry.
An AppKind lists plain egress from machines-api 0.35.0 (`egress`), so the
hosts can follow the image.

A preview that joins a persistence layer deploys from the same directory
with `--config ../deployment/fly/fly.preview.toml`, after
`fly apps create <app> --kind onyx-app --root <layer>`. The layer's
three apps, `<layer>-rustfs`, `<layer>-opensearch` and
`<layer>-background`, are the layer workflow's, of kind `onyx-data`, and
deploy from `deployment/fly/layer-rustfs/`, `deployment/fly/layer-opensearch/`
and `fly.layer-background.toml`, before any preview. Every member gets the
layer's connection settings at boot from its `machines-api-set-secrets`,
so none is set by hand. machines-api runs `<layer>-background` exactly while the layer has
previews (`sets.runsWithMembers` on `onyx-data`, machines-api 0.36.0): it is
suspended once the last preview has been gone for the idle window, five
minutes, and resumed when a preview is created. `fly machine stop` holds it
down for 30 minutes or until its next deploy.

## Branches

Each fork has dated branches named `holos-<date>`, such as
`holos-2026-11-25`. A dated branch is cut from the upstream head on that date,
from an earlier commit of it when the head does not build with the other fork,
or from an upstream release when that is what the platform should run,
and carries the distro's commits on top. Once pushed, it is never rewritten,
force pushed or deleted, and no tag is moved to it. A rebase makes a new
dated branch instead.

In every fork but flyctl and onyx-foss, the newest dated branch is the
default branch, so a clone of the fork checks out what the distro builds.
Those forks have no separate moving `holos` branch, because it would have to
be rewritten at each rebase.

The flyctl fork has one. Its default branch is `holos`, which always points at
the same commit as the newest dated branch, so a person who builds `fly` uses
one branch name across rebases. A rebase pushes the new dated branch first and
then resets `holos` to it with a force push. The dated branches keep every
commit `holos` pointed at from 2026-12-09 on. Pin a commit of a dated branch,
never `holos`. After a rebase, update a clone with `git fetch` and
`git reset --hard origin/holos`, which discards local changes, not with
`git pull`.

The onyx-foss fork's default branch is `holos` too, and it has no dated
branch: on 2026-12-11 its one dated branch, `holos-2026-12-04`, was renamed
to `holos`, since the work on the demo runs over several days and the date
read as stale. No cluster pins onyx-foss, and the layer workflow in
holos-run/previews deploys by commit, so a commit of `holos` is the pin.

## Protection

Whoever can push to a `holos-*` branch decides what the
[Publish images](#images) workflow builds and Argo CD deploys, so each fork
has a repository ruleset on `refs/heads/holos-*` that:

- blocks deletion,
- blocks force pushes (non-fast-forward updates), and
- requires signed commits.

Pull requests are not required. Creating a new `holos-*` branch is allowed,
which is how a rebase lands. Name a pull request's branch so that it does not
start with `holos-`: the ruleset then refuses to delete it after the merge, a
fork's images workflow builds it, and holos-run/previews accepts its commits as
the onyx-foss fork's own.

The pattern does not match flyctl's `holos` branch, which a rebase has to force
push. Nothing on GitHub requires its commits to be signed. Push to it only a
commit that is already on a dated branch, where the ruleset checked it.

onyx-foss's ruleset also names `refs/heads/holos`, its default branch, so
`holos` there is protected like a dated branch, and a rebase of it needs a
bypass ([onyx-foss](#onyx-foss), Rebasing). For onyx-foss, the ruleset below
includes `refs/heads/holos` beside `refs/heads/holos-*`.

The signed commit rule applies to commits new to the fork, which for a
rebase are the upstream commits since the last one as well as the distro's
commits. Older upstream history has unsigned commits: about 330 in Substrate,
the latest on 2026-09-15, and 232 in kagent, the latest on 2026-09-02. Those
were copied in when the forks were made, so they do not count. Every upstream
commit since mid-September is a squash merge that GitHub signed with its
web-flow key, so rebases pass for now. Upstream Substrate's `release-1.0`
branch is the exception: most of its commits are unsigned, so a fork pin has
to come from `main` until the rule is revisited. If `main` lands an unsigned
commit again, pushing the next dated branch fails, and the rule has to be
revisited.

The ruleset is created with the GitHub API, once per fork:

```sh
gh api -X POST repos/holos-run/<fork>/rulesets --input - <<'EOF'
{
  "name": "holos branches",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/heads/holos-*"], "exclude": []}},
  "rules": [
    {"type": "deletion"},
    {"type": "non_fast_forward"},
    {"type": "required_signatures"}
  ]
}
EOF
```

## Rebasing on upstream

### Substrate and kagent

A rebase moves both forks to the upstream heads of the day, or to the newest
commits that build together ([Pins](#pins)). Substrate goes first, since
kagent's replace points at it. A pushed branch cannot be taken back, so try the
pair before pushing either: point kagent's replace at a local clone of
Substrate, `go mod edit -replace go.ate.dev/substrate=<path>`, and run step 5.
Commits are signed and carry a DCO sign-off (`git commit -s`).

1. Fetch upstream in each fork's clone. The upstream remote is
   `https://github.com/agent-substrate/substrate.git` for Substrate and
   `https://github.com/kagent-dev/kagent.git` for kagent:

   ```sh
   git remote add upstream <upstream URL>  # once per clone, unless gh made it
   git fetch upstream
   ```

2. Cut the new dated branch from the upstream head:

   ```sh
   git switch -c holos-<date> upstream/main
   ```

3. Bring the distro's commits over from the previous dated branch, and drop any
   upstream has since taken:

   ```sh
   git cherry-pick upstream/main..holos-<previous date>
   ```

   To cut Substrate's branch from a release candidate instead, fetch the tag
   and start from it in step 2, and pick the commits after the old base:
   `git cherry-pick <old base>..holos-<previous date>`. Run
   `hack/update/codegen.sh` after a conflict in generated code.

4. In kagent, point the replace at the new Substrate pin. Given a commit SHA,
   `go mod tidy` writes the matching pseudo-version:

   ```sh
   cd go
   go mod edit -replace go.ate.dev/substrate=github.com/holos-run/substrate@<substrate pin>
   go mod tidy
   ```

   Keep the commit to the replace, `go.sum` and any change the new Substrate
   needs; leave unrelated `go mod tidy` changes to upstream. Amend the
   replace commit rather than adding a new one, so the fork keeps one commit
   per change.

5. Build and test in `go/`:

   ```sh
   go build ./...
   go vet ./...
   go test ./core/internal/substrate/... ./core/internal/a2agateway/... \
     ./core/internal/service/sandbox/... ./core/pkg/app/...
   ```

   If upstream Substrate changed an API kagent uses, fix kagent's use of it
   in the replace commit and say so in its message.

6. Push the new branch. The ruleset lets a new `holos-*` branch be created
   and checks that every commit new to the fork is signed.

   ```sh
   git push origin holos-<date>
   ```

7. Make it the fork's default branch:

   ```sh
   gh repo edit holos-run/<fork> --default-branch holos-<date>
   ```

8. Update the pins in this document, and publish the images at the new pins
   ([Images](#images)). Then bump the clusters. A Substrate bump, like a kagent
   bump, is one pull request per cluster, in rollout order: marina, treasury,
   shipyard, then ate1, and then any cluster still on the old commit, each
   healthy before the next pull request. Each changes `pins.substrate` in its
   cluster's `holos/pins/<cluster>.cue`, runs `go generate ./...` from the
   repository's root, which writes `holos/vendor/substrate/<new commit>/`, and
   renders ([holos/README.md](../holos/README.md), Substrate, Bumping the pin).
   The first also copies the substrate component's input to
   `holos/components/substrate/upstream/<new commit>/`. In the last,
   `go generate ./...` removes the old commit's tree, and the pull request
   removes its input. A cluster left alone stays on its pin.

The old dated branches stay as they are, so a pin to an older commit can
still be fetched and rebuilt.

### flyctl

The fork's changes are a stack of patches on upstream's head: one signed commit
per change, with a DCO sign-off and no merge commits. Each rebase carries the
whole stack to a new dated branch, and `holos` follows it ([Branches](#branches)).

1. Fetch both remotes, and cut the new dated branch from upstream's head:

   ```sh
   git remote add upstream https://github.com/superfly/flyctl  # once per clone
   git fetch origin
   git fetch upstream
   git switch --no-track -c holos-<date> upstream/master
   ```

2. Bring the patches over, oldest first, and drop any upstream has since taken:

   ```sh
   git cherry-pick -S upstream/master..origin/holos
   ```

   When upstream's head breaks a patch, fix it in that patch's commit, not in a
   new one. Upstream's own tests can do this: `internal/command/root` checks the
   help of every command, the fork's included.

3. Add a new patch, if there is one, on top with `git commit -s -S`. Keep its
   hooks in upstream's files small, and give it a test that fails if a later
   rebase loses it.

4. Compare the old stack with the new one, check the signatures, then build and
   test:

   ```sh
   git range-diff $(git merge-base upstream/master origin/holos)..origin/holos upstream/master..HEAD
   git log --format='%h %G? %s' upstream/master..HEAD
   go build ./...
   go test ./...
   ```

   Some of the Rails tests in `scanner` fail on a machine without `rake`, on
   upstream's head too.

5. Push the dated branch, then reset `holos` to it. The lease refuses the push
   if someone moved `holos` since the fetch in step 1:

   ```sh
   git push origin holos-<date>
   git push --force-with-lease=holos:$(git rev-parse origin/holos) origin holos-<date>:holos
   ```

   The default branch stays `holos`.

6. Update this document: the pin, the base and the patches in
   [What each fork carries](#what-each-fork-carries), and the build's version.

To add a patch between rebases, commit it on top of the newest dated branch and
push that commit to the dated branch and then to `holos`. Both are fast
forwards. Do not merge a pull request with a merge commit: step 2 cannot
cherry-pick one.

## Images

The images and charts built from the forks are published to ghcr.io under
holos-run by the Publish images workflow,
[`.github/workflows/publish-images.yaml`](../.github/workflows/publish-images.yaml),
which runs [`cmd/publish-images`](../cmd/publish-images) on a GitHub-hosted
runner. ghcr.io is their origin, not a mirror: they are holos-run's builds of
holos-run's forks. They are public, so a cluster pulls them anonymously, and
they outlive the treasury cluster, whose Quay is rebuilt with it. Quay holds
none of them.

| Fork | Published | Built by |
| --- | --- | --- |
| Substrate | `ghcr.io/holos-run/substrate/<name>` | the fork's `ate-setup publish release-images` |
| kagent | `ghcr.io/holos-run/kagent/controller`, `ghcr.io/holos-run/kagent/ui` | the fork's `make build-controller` and `make build-ui` |
| kagent | `oci://ghcr.io/holos-run/kagent/helm/kagent`, `oci://ghcr.io/holos-run/kagent/helm/kagent-crds` | the fork's `make helm-version`, then `helm push` |
| none: this repository's [`images/temporal-server`](../images/temporal-server) | `ghcr.io/holos-run/temporal-server` | `docker buildx build` of the module's `Dockerfile` |
| none: this repository's [`images/render-worker`](../images/render-worker) | `ghcr.io/holos-run/render-worker` | `docker buildx build` of the module's `Dockerfile`, from the repository's root |
| none: this repository's [`images/pr-previews`](../images/pr-previews) | `ghcr.io/holos-run/pr-previews` | `docker buildx build` of the module's `Dockerfile`, from the module's directory |

The Substrate images are ate-idp-server, ateapi, atecontroller, atelet,
atenet, ateworker-gvisor, ateworker-microvm, kubernetes-secrets,
objectstore-plugin, podcertcontroller and envoy-dataplane at the pin. The
program does not keep its own list: it reads the set from the checked-out
fork's `cmd/ate-setup/internal/images/images.go`, the `released` import paths
and the `releasedDockerfiles` images, and fails if what `ate-setup` reports
pushing differs from it. A rebase that adds or drops an image changes what is
published, and the platform's pins have to follow.

The Temporal server image is not from a fork. It is upstream's
`temporalio/server` of the same release with one file changed: the
`temporal-server` binary, built from `images/temporal-server`, a Go module of
its own, whose `main.go` is upstream's `cmd/server/main.go` at the version its
`go.mod` requires, go.temporal.io/server v1.32.2, but for two statements: one
wraps the configured Authorizer in the member authorizer, and one wraps the
configured ClaimMapper so the authorizer can restrict the render hook's
client to signal-with-start (`authorizer.go`;
[holos/README.md](../holos/README.md), Temporal). The binary is built as
upstream builds it, with go1.26.10, `CGO_ENABLED=0` and `-s -w`, against
the same module versions. The `Dockerfile` copies it over upstream's in
`temporalio/server:1.32.2`, pinned by index digest, so the user, the working
directory, the entrypoint and every other file are upstream's. It builds
with `-trimpath -buildvcs=false`, so the binary's build information
(`go version -m`) records no git revision or time; the image's
`org.opencontainers.image.revision` label names the commit instead. The module is
apart from the root module so that the root keeps its one dependency while
this one takes Temporal's whole tree; CI's Temporal server job vets and
tests it.

Every image is built for `linux/amd64` and `linux/arm64`. kagent's sandbox
guest and harness images and its CLI are not built: they carry no fork
change, and the platform pins kagent's own at the nearest release. The charts
are kagent's as packaged, so their default image values still name
kagent-dev's images; the platform sets the image values by digest.

### Versions

Each fork's images and charts are tagged
`0.0.0-holos.<YYYYMMDD>.<7-character SHA>`, with a `v` in front for
Substrate, whose publish command accepts only a `vMAJOR.MINOR.PATCH[-PRERELEASE]`
tag. Helm wants a chart version without the `v`. At the pins above they are
`v0.0.0-holos.20261217.b3b3685` for Substrate, and
`0.0.0-holos.20261223.30aa55b`, `0.0.0-holos.20261217.9214250` and
`0.0.0-holos.20261125.c1dbae1` for kagent.

The Temporal server image is tagged `<upstream>-holos.<n>`, such as
`1.32.2-holos.1`: upstream's release, which upstream tags its own image with,
and the distro's build of it, the number in `images/temporal-server/VERSION`.
`n` starts at 1 for each upstream release and goes up by one, in the same
pull request, whenever the module or its `Dockerfile` changes with no new
upstream release. The program refuses a version that is not that file's, or
whose upstream release is not the one `go.mod` requires and the
`Dockerfile`'s base is tagged with, and the module's own test checks the file
against the server it builds.

The date is the commit's committer date in UTC, not the day of the run, so
publishing one pin again gives the same tag. SemVer forbids a leading zero in
an all-digit identifier and Helm enforces it, so an abbreviation such as
`0412345` is written `g0412345`, as `git describe` writes every abbreviation.
The version claims no upstream release; it only sorts by date and differs for
every pin. The platform deploys digests, never tags.

Every run builds and pushes everything it reports, so it attests only what it
built. The program runs Substrate's publish command with overwrite on, which
otherwise builds nothing when the registry already holds the tag. Publishing a
pin again therefore moves its tags to new digests. A digest pinned earlier
stays in the registry, untagged.

### Publishing

Dispatch the workflow with the pins, each a full commit SHA on a `holos-*`
branch of its fork:

```sh
gh workflow run publish-images.yaml --repo holos-run/distro \
  -f substrate_sha=b3b3685255cd5e21a1fb66bddf92d342d2fa40e0 \
  -f kagent_sha=30aa55b2ec48cb638e64e251e4a7aac73ed9c441
gh run watch --repo holos-run/distro \
  "$(gh run list --repo holos-run/distro --workflow publish-images.yaml --limit 1 --json databaseId --jq '.[0].databaseId')"
```

Any input may be left out to publish the rest alone, such as
`-f kagent_sha=<pin>` by itself; the run fails if all are empty. The program
refuses a SHA that is not on one of the fork's `holos-*` branches before
building anything. GitHub serves any commit in a fork network from
every fork in it, so a commit fetched by SHA alone could be anyone's.

The Temporal server image is built from this repository's checkout, so the
branch the workflow is dispatched on decides what is built, as a `holos-*`
branch does for a fork. The program builds it only from `main`, and only
when the module has no change that is not committed, since the image's
`org.opencontainers.image.revision` label names the commit. It checks both,
and the version, before it builds anything, the forks included. Dispatch it on
`main`, the default, with the version `images/temporal-server/VERSION`
says there:

```sh
gh workflow run publish-images.yaml --repo holos-run/distro --ref main \
  -f temporal_server_version=1.32.2-holos.1
```

The render worker image ([`docs/render-worker.md`](render-worker.md)) is
built the same way, from `main` and a clean checkout, with the version
`images/render-worker/VERSION` says, and pinned in shipyard's
`renderWorker` pin:

```sh
gh workflow run publish-images.yaml --repo holos-run/distro --ref main \
  -f render_worker_version=0.1.0
```

The PR previews controller's image ([`docs/pr-previews.md`](pr-previews.md))
is built the same way, from `main` and a clean `images/pr-previews`, with the
version `images/pr-previews/VERSION` says, and pinned in marina's
`prPreviews` pin:

```sh
gh workflow run publish-images.yaml --repo holos-run/distro --ref main \
  -f pr_previews_version=0.2.0
```

The Publish job pushes with the job's `GITHUB_TOKEN`, so no secret is stored
for it. Its summary lists every reference it pushed, as
`<name>:<tag>@<digest>`, and the Attest jobs, one per image and chart, attest
those digests.

ghcr.io refuses writes to a package for a moment after the push that creates
it, with `DENIED: requested access to the resource is denied`. The first
dispatch failed that way on each new package in turn. So the program retries
a publish whose output carries that message, up to 16 times, 20 seconds
apart. Each retry rebuilds from the job's warm cache and pushes the same
content again. Any other failure is not retried.

### Where the digests go

The run's output is the source of the digests: the Publish job's summary
lists each `<name>:<tag>@<digest>`, and the program writes the same subjects
as JSON with `-out`. A person copies them by hand into the pin file of each
cluster that is to move, `holos/pins/<cluster>.cue` (`substrate` and `kagent`,
and `temporal` for the Temporal server image), and
commits them. The Temporal server image takes its tag too, in
`pins.temporal.server`, with its digest in `digests.server`; the temporal
component's `images.server` names `ghcr.io/holos-run/temporal-server`
([holos/README.md](../holos/README.md), Temporal, Members and the member
authorizer). The run never commits, and a merge moves only that cluster. The
components read the pins from there ([holos/README.md](../holos/README.md),
Substrate, Bumping the pin, and Temporal).
Everything in the platform names these images and charts by digest, pulled
anonymously, with no pull secret and no private CA.

### Package visibility, once

A package created in the organization by a workflow is not necessarily
public. After the first run of a new package, such as `temporal-server`'s,
list the packages and their visibility. Listing packages needs the
`read:packages` scope, which a `gh` login does not have by default:

```sh
gh auth refresh -h github.com -s read:packages
gh api --paginate 'orgs/holos-run/packages?package_type=container' \
  --jq '.[] | select(.name | test("^(substrate|kagent)/|^temporal-server$|^render-worker$|^pr-previews$")) | "\(.visibility)\t\(.name)"'
```

Make each private one public under the package's settings, Danger Zone,
Change visibility; the API cannot. In the same settings, check that Manage
Actions access gives holos-run/distro write access, which the next run needs
to push to a package that already exists. Then check an anonymous pull with
an empty docker config:

```sh
DOCKER_CONFIG="$(mktemp -d)" docker pull ghcr.io/holos-run/kagent/ui@sha256:<digest>
```

Checked on 2026-10-29, after
[run 40798960644](https://github.com/holos-run/distro/actions/runs/40798960644)
published the 2026-10-28 pins:

- **Public.** All 15 packages were public with no change in their settings.
  Their manifests resolve with an empty docker config. `docker pull` of
  `kagent/ui` and `helm pull` of the `kagent` chart work anonymously from the
  claude VM. A pod on `treasury-general-3` pulled `substrate/atelet` by digest
  with no pull secret.
- **Distro can write.** The run pushed to `substrate/envoy-dataplane` and
  `substrate/ate-idp-server`, which an earlier failed run had created, so
  holos-run/distro has write access to packages that already exist.
- **Not run.** The `gh api` listing above, which needs `read:packages`.

### Attestations

Each image and chart has a build provenance attestation from
`actions/attest-build-provenance`, pushed to the registry beside it. Verify
one by digest:

```sh
gh attestation verify oci://ghcr.io/holos-run/substrate/ateapi@sha256:<digest> \
  --repo holos-run/distro \
  --signer-workflow holos-run/distro/.github/workflows/publish-images.yaml
```

For the Temporal server image, add `--source-ref refs/heads/main`: the
program builds it from `main` alone.

`--owner holos-run` instead of `--repo` accepts any holos-run repository's
workflow. The attestation records this repository's commit and the workflow
run that built the subject; the fork commit is the run's input. The images
carry it in their `org.opencontainers.image.revision` label; the charts carry
no revision, only their version, whose 7-character SHA names the commit.

### Running it locally

The program runs against any registry docker can push to, which is how it is
tested before a change to it merges. With a registry on localhost and a
docker-container builder on the host network, so BuildKit reaches the
registry:

```sh
docker run -d --name registry -p 127.0.0.1:5000:5000 registry:2
docker buildx create --name publish-images --driver docker-container \
  --driver-opt network=host --bootstrap
BUILDX_BUILDER=publish-images go run ./cmd/publish-images \
  -substrate-sha <sha> -kagent-sha <sha> \
  -registry localhost:5000/holos-run -platforms linux/amd64 -plain-http
```

Add `-temporal-server-version <version>` for the Temporal server image, which
builds the module as committed in the checkout it runs in; a module with a
change not committed is refused. Outside Actions the program does not check
the branch.

`-plain-http` is for `helm push`; ko, buildx and imagetools already use plain
HTTP for localhost. kagent's controller image needs QEMU to build for arm64 on
an amd64 host, and the program checks the builder has it before building
anything. kagent's Makefile runs `docker buildx use` on the builder, which
makes it docker's current builder afterwards.
