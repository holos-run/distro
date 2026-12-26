---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# The promotion organizations and their tokens

This runbook is for a platform owner. It says what the two promotion
organizations on a cluster's own Quay hold, who can write to them, and how
the render worker's tokens are copied to shipyard and rotated.
[`render-worker.md`](render-worker.md) is the worker's own runbook. It is part of
the Attested_Promotion planning project: the render worker on shipyard
pushes what it renders to `candidates` on the target cluster's Quay, and its
promote step copies what passed the gates to `trusted`, which the target's
Kargo and Argo CD read.

marina, shipyard, treasury and ate1 have them: they render where the
cluster runs Quay and names `kargo` (`Promotion`, `holos/components/promotion.cue`). The names are
reserved wherever Quay runs, so no claim can take them. shipyard's are made
the same way, and the worker that runs on shipyard renders and promotes
shipyard too, so its copies of shipyard's robots are copied within the one
cluster.

## What is there

Two holos-controller `Organization`s in the `quay` namespace, `candidates`
and `trusted`, each with the team `platformowners` synced from
`/platform/owners` as admin, as every organization of the platform has, and
these robots. Each robot holds its role on every repository of its
organization: the controller grants it on each repository that exists, and
an organization default permission gives it on each repository made later.
Each Secret
carries the annotation `quay.holos.run/token-fingerprint`, `sha256:` and the
hex SHA-256 of the token, and `status.robots[].tokenFingerprint` of the
`Organization` holds the same value.

| Robot | Role | Secret on the target cluster | Copy on shipyard | Who uses it |
| --- | --- | --- | --- | --- |
| `candidates+render` | write | `seabank-prj-platform/candidates-render` | `seabank-render/<cluster>-candidates-render` | the worker's render step |
| `candidates+promote` | read | `seabank-prj-platform/candidates-promote` | `seabank-render/<cluster>-candidates-promote` | the worker's promote step, for the gates and the copy |
| `trusted+promote` | write | `seabank-prj-platform/trusted-promote` | `seabank-render/<cluster>-trusted-promote` | the worker's promote step alone |
| `trusted+sync` | read | `argocd/trusted-sync` (Argo CD `repo-creds`, `oci://quay.$domain/trusted/`), `seabank-promotion/trusted-sync` (Kargo image credential) and `kyverno/trusted-sync` (a Docker config) | none | Argo CD, the platform's own Kargo `Warehouse`, and Kyverno's check of each `Application`'s digest |
| `candidates+breakglass` | write | `seabank-prj-platform/candidates-breakglass` | none: never copied | break-glass, by hand from a laptop |
| `trusted+breakglass` | write | `seabank-prj-platform/trusted-breakglass` | none: never copied | break-glass, by hand from a laptop |

Each organization also has `<organization>+holos-owner`, the controller's
ownership marker, with no repository permissions and no Secret.

`seabank-prj-platform` is the management project, which only the platform's
owners read. `seabank-promotion` is the namespace of the platform's own Kargo
`Project`, so its `Warehouse` alone finds the credential there: a `Project`
reads the credentials of its own namespace and of `kargo-shared-resources`,
the Kargo chart's shared namespace, and of no other. Nothing goes into the
shared namespace, since every `Project` on the cluster could use it there.
A robot that names it as the namespace of a Secret does not render
(`Quay.organizations`, `holos/components/quay.cue`), and
`TestKargoCredentialIsTheProjects` (`holos/rendertest`) fails when the
committed render of any cluster puts a Secret in it by any other way, or lets
something put one there.

Each Secret has a `ReferenceGrant` that names it alone. The one in
`seabank-promotion` is the kargo component's, since the quay component syncs
before the kargo component makes that namespace, and the one in `kyverno` is
the kyverno component's, for the same reason. Kyverno reads registry
credentials only from Secrets in its own namespace.

The break-glass robots are separate from the worker's, so the worker's
`trusted+promote` is the worker's alone, and Quay's logs tell break-glass
from the worker. Their tokens stay on the target cluster. Break-glass reads
them there, with the target's kubeconfig, when it runs, as
[`bootstrap-and-break-glass.md`](bootstrap-and-break-glass.md) says; nothing
copies them to shipyard.

The repositories `components` and `apps`, in each organization, are
holos-controller `Repository` records, private. A robot cannot make a
repository by pushing to it: Quay makes one on push only for a user who may
create repositories in the organization, which a robot is only through a
team, and the controller puts its robots in no team. A push to a repository
that does not exist is refused with 401. A new artifact needs its repository
in `Promotion.repositories` first.

### Private

Every repository in both organizations is private. Quay makes a repository
pushed to private (`CREATE_PRIVATE_REPO_ON_PUSH`, stated in the quay
component), and the `Repository` records say `private`. Quay allows anonymous
access (`FEATURE_ANONYMOUS_ACCESS`), for the demo organization's public
image, so an anonymous pull of a private repository gets a token with no
actions, and the pull is refused.

### The webhook to Kargo

Quay tells the cluster's Kargo of each push to `trusted/apps`, so the
`Warehouse` looks for the new tag within about ten seconds, not at its next
poll. The names are in `Promotion.kargo.receiver`
(`holos/components/promotion.cue`).

- `trusted-apps`, the `Repository`, has `webhook.urlSecretRef`, from which
  holos-controller makes a `repo_push` notification in Quay. Quay's
  notification worker looks for work every ten seconds.
- Kargo's external webhooks server receives it, inside the cluster, at
  `https://kargo-external-webhooks-server.kargo.svc/quay/<hash>`, finds the
  `ProjectConfig` whose receiver has that path, and refreshes the
  `Warehouse`s of its project that subscribe to the repository in the
  notification's `docker_url`, which is `quay.$domain/trusted/apps`.
- Quay signs nothing, so the URL is the credential. Kargo makes the hash from
  the project's name, the receiver's name and a secret. External Secrets
  generates the secret once, `kargo-receiver` in `quay`, makes the URL from it
  by the same rule in `kargo-receiver-url`, and copies the secret to
  `seabank-promotion` for Kargo. No step is by hand, and neither value is in
  git. Whoever has the URL can only make the `Warehouse` look again.

Quay stops a notification after three failed deliveries in a row, and it
retries each one, so Kargo's server being down for about 100 seconds after one
push is enough. holos-controller starts it again, from release 0.33.4, when it
next reconciles the `Repository`, at most 30 minutes later. Until then the
`Warehouse` polls.

A new webhook that does not arrive shows in two places: Quay's log, as
`Webhook was unable to be sent` or a status that is not 2xx, and Kargo's, which
logs each request it routes at `LOG_LEVEL: DEBUG`:

```sh
kubectl -n quay logs deploy/quay -c quay --since=10m | grep notificationworker | grep -v apscheduler
kubectl -n kargo logs deploy/kargo-external-webhooks-server --since=10m
```

To rotate the URL, rotate the generated secret (`holos/README.md`, Generated
secrets), then delete the Secrets `kargo-receiver` in `seabank-promotion` and
`kargo-receiver-url` in `quay`, which External Secrets writes again.

### Referrers

`FEATURE_REFERRERS_API` is on, Quay 3.17's default, stated in the quay
component. `cosign attest` (v3) stores the attestation as an OCI referrer of
the artifact, a manifest whose `subject` is the artifact, with no `.att`
tag, and `GET /v2/<organization>/<repository>/referrers/<digest>` lists it.

`cosign copy` does not carry a referrer. cosign v3.1.6 marks the command
deprecated and names `oras copy -r` in its place; both v3.1.6 and v2.6.6
copied the artifact and pushed a tag `sha256-<digest>` holding the artifact
again, and the referrers API in the destination listed nothing. Copy with
`oras cp -r` and the referrers API on both sides:

```sh
oras cp -r --from-distribution-spec v1.1-referrers-api --to-distribution-spec v1.1-referrers-api \
  quay.$domain/candidates/<repository>:<tag> quay.$domain/trusted/<repository>:<tag>
```

Without `--to-distribution-spec v1.1-referrers-api`, oras also writes the
referrers tag schema's index, a tag `sha256-<digest>`, since Quay does not
answer a manifest push with the `OCI-Subject` header. A `Warehouse` that
lists tags then finds that index, and fails with `empty V2 manifest list or
OCI index is not supported`. Either copy with the option or give the
`Warehouse` an `allowTags` that leaves out `sha256-`.

The two robots of one copy are on one host, and a Docker config holds one
credential per host. The test below kept the two apart by naming the source
`quay.$domain:443`, a second key in the same config; `cmd/promote` passes a
credential per repository instead.

## Who can push to trusted

The trust set of `trusted`, as it stands:

- `trusted+promote`, the worker's robot, whose token is in the target
  cluster's `seabank-prj-platform` and in shipyard's `seabank-render`.
- `trusted+breakglass`, whose token is in the target cluster's
  `seabank-prj-platform` alone.
- The organization's admins: the members of `/platform/owners`, through the
  team `platformowners`, which a member joins at their next login to Quay
  (on 2026-12-08 it had none yet in either organization), and `svc-quay-controller`, the platform controller's
  user, which made the organization and so is in its `owners` team.
- Quay's superusers (`SUPER_USERS`, `Quay.superUsers`): `svc-quay-controller`
  and the site's owners. With `FEATURE_SUPERUSERS_FULL_ACCESS` on, a
  superuser's session or token with the `super:user` scope may write to any
  repository. The controller's token, `quay-controller-token` in
  `seabank-prj-platform`, has that scope.
- Anyone who can read a Secret above, on the target cluster or on shipyard:
  the cluster admins of either, the platform's owners, and every
  ServiceAccount that a ClusterRole lets read every Secret: Argo CD's
  application controller, server and notifications controller,
  external-secrets, kro, cert-manager and its cainjector, CloudNativePG,
  istiod, cilium-operator, ceph-csi's provisioner and node plugin, and
  `seabank-controller-manager`; on the clusters that promote also Kargo's management controller
  and webhooks server, and on shipyard temporal-worker-controller.
- The controller's superuser token is in `seabank-prj-platform/quay-controller-token`
  and its copy in `seabank-controller/seabank-controller-quay-creds`; either
  can write to `trusted`.

Every one of them can push to `trusted`. What reaches Argo CD is narrower:
the check before the sync (below) lets an `Application` sync only a digest
with an attestation from a committed key. So a push to `trusted` deploys
nothing unless its pusher can also sign as the worker or as break-glass.

### The check before the sync

Three policies, rendered by the kyverno component on a cluster that
promotes (`Promotion.policy`, `holos/components/promotion.cue`;
Attested_Promotion, items 11 and 12), hold every `Application` and the
check itself:

- **`trusted-application-sources`**, a `ValidatingAdmissionPolicy`, in the
  API server, with no network, on every `Application` in any namespace:
  every source is `oci://quay.$domain/trusted/apps` or
  `oci://quay.$domain/trusted/components`, exactly, at a `sha256:` digest;
  no source hydrator; the cluster itself as the destination; no Helm,
  Kustomize, plugin or Jsonnet; a sync operation, when a write sets or
  changes it, carries no manifests and names the spec's own source, sources
  and revisions; and only Kargo's controller (the root's), Argo CD's
  application controller (every other platform `Application`'s, synced from
  the root's attested artifact) and `system:masters` create a platform
  `Application`, change its spec or move it out of the `platform` project.
  Argo CD's server writes as its own ServiceAccount for every user, so the
  UI and the `argocd` CLI can sync a platform `Application` but not change
  it: not point `kyverno` at an older attested artifact whose policies only
  warned, say. One exception, on a cluster that sets `projectRepositories`:
  an `Application` in a project's own namespace, in its AppProject
  `project-<project>`, syncs a git repository that the project connected,
  unattested, and only the kinds marked for git
  ([Keep a project's resources in git](project-git.md)).
- **`trusted-artifacts-attested`**, a Kyverno `ImageValidatingPolicy`, in
  Kyverno's webhook, which the API server calls only when an `Application`
  is created or its `spec` changes, and not in a dry run, which persists
  nothing (its `matchConditions`): each digest has an SLSA v1 provenance
  attestation that verifies with `holos/attestation-keys/worker.pub` or
  `breakglass.pub`, and that names the cluster and the artifact. Kyverno
  reads the attestation from `trusted` with `kyverno/trusted-sync`.
- **`kyverno-guard`**, a `ValidatingAdmissionPolicy` that keeps the other
  two: Kyverno's `Deployment` and its scale, its `ConfigMap`, whose
  `webhooks` selector Kyverno merges into the policy's webhook, the
  `trusted-sync` `Secret`, every `policies.kyverno.io` object, the CRDs of
  the `ImageValidatingPolicy` and the `Application`, the `kyverno` and
  `argocd` namespaces, and the `Application`s `argocd-apps` and `kyverno`
  change only through Argo CD's application controller (the `Secret`
  through the holos-controller, which writes it), the storage version
  migrator of `kube-controller-manager`, which rewrites objects unchanged,
  or `system:masters`; and
  Kyverno's replicas stay at one or more for everyone but
  `system:masters`.

All refuse (`Deny`, and the webhook's `failurePolicy: Fail`), so an error,
such as Quay being down or Kyverno unreachable, refuses too. Auto-sync,
self-heal and status writes change no `spec`, so they do not call the
webhook and go on while Kyverno is down; the two `ValidatingAdmissionPolicy`s
hold then too. While Quay is down Argo CD itself stops: it resolves each
`Application`'s digest in Quay on every refresh, so every `Application`
reads `Unknown` and self-heal waits for Quay, with or without the policies.

The webhook fails closed while Kyverno is at zero, too. Kyverno 1.20.0
deletes its webhook configurations as it stops when its `Deployment` asks
for no replicas or is deleted, with `deletecollection`; its ClusterRole here
leaves that verb out, which nothing else in Kyverno uses, so the
configurations stay. Only their deletion lifts the check
(`docs/bootstrap-and-break-glass.md`, Lifting the webhook). While Kyverno
runs, it writes a changed or deleted configuration back within a second.

Admission policies cannot guard admission objects: a
`ValidatingAdmissionPolicy`, its binding and a webhook configuration are
kept by RBAC alone. On a cluster that promotes, Argo CD's server deletes
and patches only the API groups the platform and the claims run
(`ServerActionGroups`, the argocd component), not
`admissionregistration.k8s.io`, Kyverno's groups, the CRDs or the
aggregated APIs, where the chart's default is every group.

So the trust set of what reaches Argo CD is:

- **Closed:** anyone who can push to `trusted` but cannot sign with a
  committed key. That is every holder of `trusted+breakglass` without the
  break-glass private key, Quay's superusers and the organization's admins,
  and every reader of the target cluster's Secrets, `trusted-promote`,
  `trusted-breakglass` and `quay-controller-token` among them. An artifact
  they push becomes `Freight` (the `Warehouse` does not check), and its
  `Promotion` fails at `argocd-update` with the policy's message; the root
  keeps its digest. A hand edit of an `Application` to it is refused.
- **Closed, directly:** Argo CD's users, through its server, and every
  controller but Argo CD's application controller, on the check itself.
  None may, as itself, move a platform `Application`, scale Kyverno to
  zero or delete it, change its `ConfigMap`, the policies, the two CRDs or
  the `Application`s that hold them, or delete the `kyverno` or `argocd`
  namespace. That had been open, through RBAC, to Argo CD's server, KRO,
  istiod, CloudNativePG, ate-controller, trust-manager and Kargo's
  management controller and webhooks server, among others. Several of
  them can still act as another identity, which the next item lists.
- **Not closed: a compromise of shipyard.** The worker's private key is the
  Secret `seabank-render/promote-worker-key` on shipyard, readable by
  shipyard's cluster admins and by every ServiceAccount above that reads all
  Secrets there, the same principals as shipyard's copy of `trusted-promote`.
  Whoever reads both can attest and push anything, and it will sync.
  Narrowing that is the Security_Backlog item "Narrow the custody of the
  promote worker's signing key": a namespace and RBAC that only the promote
  activity reads, and no wide Secret readers on shipyard, or a KMS key that
  signs without releasing it, which leaves the policy's public key as it is.
- **Not closed: Argo CD's application controller and Kyverno.** The
  application controller may change anything, and so may whoever can make
  it apply something: today only the root's attested artifact. Kyverno's
  own ServiceAccount may delete its webhook configurations one by one and
  write `ValidatingAdmissionPolicy`s. Both are the check's own machinery.
- **Not closed: whoever can act as the application controller or
  Kyverno.** The guard and the identity rule trust the application
  controller's and Kyverno's ServiceAccounts, so whoever can get a token
  for one, impersonate it, run a pod as it, change the workload that runs
  it, or grant itself more can do what they do. RBAC on marina, read with
  `kubectl auth can-i` after the guard, lets these do one of those in the
  `argocd` or `kyverno` namespace:
  - Kargo's management controller (impersonate and token requests for
    ServiceAccounts, `bind` and `escalate` on ClusterRoles) and its
    webhooks server (impersonate and token requests);
  - KRO (token requests, `bind` and `escalate`, and `patch` of
    `Deployment`s and `StatefulSet`s in `argocd`);
  - istiod, ate-controller and CloudNativePG (token requests and `patch`
    of `Deployment`s in `argocd`; CloudNativePG and cert-manager create
    pods there);
  - Argo CD's server (`patch` of `Deployment`s and `StatefulSet`s in
    `argocd`, the application controller's among them, which the UI's
    restart uses), and every principal that may create `Secret`s in
    `argocd` and read them back, which a ServiceAccount token `Secret`
    turns into a token.

  These are the charts' own grants. Closing them needs either narrower
  RBAC for those controllers, or a wider guard: token requests, token
  `Secret`s, pods and workload changes for the two ServiceAccounts, from
  anyone but their own controllers and `system:masters`.
- **Not closed: the webhook configuration's other writers.** RBAC lets
  cert-manager's cainjector and CloudNativePG patch any webhook
  configuration, istiod update one, and Kubernetes' garbage collector,
  namespace controller and storage version migrator write them. Kyverno
  writes its own back within a second of a change, so a change holds only
  for that second; a lasting one needs Kyverno stopped too, which the guard
  leaves to `system:masters`.
- **Not closed: Argo CD's local `admin`.** It is still enabled, and its
  initial password is in `argocd/argocd-initial-admin-secret`, so every
  reader of Secrets in `argocd` can act as an Argo CD admin. Through the
  server that is now only what the server may do: sync, and the actions on
  the groups above. The README's login as `admin` (holos/README.md, Argo
  CD) still uses it.
- **Not closed, by design:** the break-glass private key, on a platform
  owner's machine, which can attest anything; and a cluster admin,
  `system:masters` or a member of `/platform/owners`, who can delete the
  policies, their bindings and Kyverno's webhook configuration, or scale
  Kyverno to zero (Argo CD's self-heal puts the policies and the replicas
  back, and Kyverno its configuration while it runs). The guard exempts
  `system:masters` alone; an owner through Keycloak is refused by it but
  may delete its binding.
- **Accepted:** an older attested digest. An attestation proves that the
  digest passed the gates once, not that it is the newest. Rollback, the
  direct pin (as `system:masters`) and a claim's owner can choose one.

`PolicyException`s are off (`features.policyExceptions.enabled: false` in the
kyverno component), and nothing is exempt but `system:masters` from the
identity rule or the guard. Both `Application` policies match every
namespace, so they already hold if Argo CD ever reads `Application`s in
other namespaces (`application.namespaces`).

A tag of cmd/render's form with a count above the real ones, such as
`99999999-20991231T000000Z-000000000000`, still stalls promotion, attested
or not: the `Warehouse` keeps it as the newest and makes no `Freight` of a
real one. It no longer deploys, but to recover, freeze the `Stage`, promote
the last good `Freight`, and delete the tag from `trusted/apps` and the
`Freight` the `Warehouse` made of it (`docs/bootstrap-and-break-glass.md`,
Rollback, A rogue tag).

The claims' owners: a claim's `AppProject` allows any revision of
`trusted/components`, but no owner can change the claim's `Application`
(`components/project`), which has no role for them. Helm
parameters, Kustomize patches, plugins and Jsonnet are refused on a claim's
`Application` too: no claim uses them, and the choice can be undone in
`holos/components/kyverno/policy.cue` by putting back the platform
project's condition on that rule.

`trusted+sync`, `candidates+render`, `candidates+promote`, anonymous users and
every claim's robots cannot: a push to `trusted` with `trusted+sync` or
`candidates+render` is refused.

### Can FEATURE_SUPERUSERS_FULL_ACCESS be turned off?

Turning it off would not break holos-controller for any organization the
controller made, and would not narrow the trust set of `trusted`. It stays on.

- holos-controller calls the ordinary organization and repository endpoints,
  never `/api/v1/superuser/`, and relies on owning what it makes: the
  creating user owns the organizations it creates, so ordinary endpoints
  suffice (holos-run/controller, `internal/quay/client.go`, package
  comment). On marina, `svc-quay-controller` is the one member of the `owners`
  team of `candidates`, `trusted`, `hello-app` and `demo`
  (`GET /api/v1/organization/<org>/team/owners/members`).
- Every `Organization` on every garage cluster has `status.created: true` on
  2026-12-08: the controller made each, and adopted none.
- What full access is for: reconciling an organization someone else made,
  the adopt path, which the controller's ownership marker refuses unless the
  `Organization` asks for it (`internal/controller/quay/organization_controller.go`,
  Claim model), and a platform owner administering, in the UI, an
  organization they are not an admin of. Every platform organization already
  makes `/platform/owners` its admins.
- It would not narrow `trusted`: the controller is an admin of `trusted`
  through `owners`, and every superuser but the controller is in
  `/platform/owners`, so admin of `trusted` through `platformowners`. Each can
  push without full access.

This was read from the code and the live organizations, not tried: turning
it off restarts Quay, and nothing here needs it. It would matter once an
organization had a superuser who is not its admin.

## The promote step and its keys

`cmd/promote` is the promote step: it takes what `cmd/render --cluster`
pushed to `candidates`, checks the gates, attests both artifacts and copies
them to `trusted`. Its package comment says what each gate checks and what
the attestation holds. A failed gate copies nothing and names the gate.

promote does not trust the render. The render step runs the code of the
commit it renders, so what it pushed and what it says are checked, not
believed: the `committed-render` gate reads the cluster's committed render,
`holos/deploy/clusters/<cluster>/` at the commit, from git objects, and
refuses a components artifact that is not exactly its files, byte for byte,
and an apps artifact that is not exactly its Applications and AppProjects,
moved to sync from `trusted`. The cluster's source and the host of its Quay
are promote's flags, `--source` and `--registry`, which the worker sets, and
a candidate that names others is refused. For a cluster that renders with a
site directory, the site's repository and the worker's clone of it are
promote's flags too, `--site-source` and `--site`: the site commit must be
signed and on the site's `main` and must pin the distro commit in its
`distro.commit`, and the render may differ from the committed
render only at its example values, by values the site's files hold
([`render-worker.md`](render-worker.md), The site).

It attests with a cosign key, never with Sigstore's public log, which would
publish every digest. Two key pairs, made with `cosign generate-key-pair`:

| Key | Private key | Public key, committed |
| --- | --- | --- |
| The render worker's | the Secret `seabank-render/promote-worker-key` on shipyard: `cosign.key`, `cosign.password`, `cosign.pub` | `holos/attestation-keys/worker.pub` |
| Break-glass's | on the platform owner's machine, not on any cluster | `holos/attestation-keys/breakglass.pub` |

The worker's Secret was made by `cosign generate-key-pair
k8s://seabank-render/promote-worker-key`, which creates it with no
`last-applied-configuration`, so the private key was never on disk. promote
reads the key's password from `COSIGN_PASSWORD`. Which committed key signed
an attestation is its builder: `https://holos.run/distro/promote/worker` or
`https://holos.run/distro/promote/breakglass`, so break-glass is recorded.
promote reads both public keys, and the commit signing keys in
`holos/signing-keys/`, from `main`'s head in git, not from the working tree.

To check an artifact in `trusted` by hand, with a Docker config of a robot
that reads `trusted`, and cosign v3 (`holos/tools.sh` does not install it:
take the release from <https://github.com/sigstore/cosign/releases> and
check it against its `cosign_checksums.txt`):

```sh
SSL_CERT_FILE=$root_ca cosign verify-attestation \
  --key holos/attestation-keys/worker.pub --type slsaprovenance1 \
  --insecure-ignore-tlog quay.$domain/trusted/apps:<tag>
```

`--insecure-ignore-tlog` is needed because no attestation is in a
transparency log, by design.

The floor, the last promoted commit, which a new one must descend from, is
read from `trusted`: the newest tag of `trusted/apps` must have an
attestation that verifies with a committed key and names that tag, the apps
artifact and the cluster, and its commit is the source commit that
attestation names. A writer to `candidates` cannot change it. promote copies
no referrer from `candidates`: the attestation it pushes to `trusted` is the
only one it vouches for. A commit is on main only if it is on main's
first-parent line, a merge or a direct push that was main's head; a commit
of a branch merged into main is refused, signed or not. Main's head itself
must be the head GitHub names now, read with `git ls-remote`, and signed by
a key in `holos/signing-keys/`, since every key promote trusts is read from
it.

With no floor, promote refuses: when `trusted/apps` has no tag, and when its
newest tag has no attestation that verifies. A platform owner makes the
first promotion to a cluster by hand with `--allow-no-floor`, for the newest
commit on main, and the worker never passes it.

The candidate, `cmd/render`'s JSON, is a trusted input: the workflow passes
it from its render step to its promote step, and break-glass from its own
render. promote checks that the registry holds what it names, the digests
and the tree digest of the render's `holos.manifest.json`, but does not
render again. Run one promotion per cluster at a time: two at once can both
pass the floor before either copies.

### Rotating a key

A worker key changes when the Secret is lost, as when shipyard is rebuilt,
or when it is rotated on purpose. The private key never leaves the cluster,
so the old public key is kept instead, for verification only:

1. Move `holos/attestation-keys/worker.pub` to
   `holos/attestation-keys/retired/worker-<date>.pub`, the date of the
   rotation, with `git mv`.
2. Delete the Secret, generate the pair again into it, and commit the new
   `cosign.pub` as `holos/attestation-keys/worker.pub`, in the same commit
   as step 1.
3. Merge it. Each cluster's policy renders an attestor for every key in
   both directories, one per call, and promote verifies with all of them,
   but signs only with a current key: a retired key's private half, if it
   still exists, is refused.

Attestations by the retired key still verify, so the newest tag in `trusted`
is still the floor, the next promotion needs no `--allow-no-floor`, and
Freight the old key attested can still be promoted again in a rollback.
Break-glass's key rotates the same way, into `retired/breakglass-<date>.pub`.

Remove a retired key only when it was stolen, and then on purpose: every
artifact it attested stops verifying on every cluster, so the rollback
horizon becomes the first promotion by the current key. Promote the newest
commit at once after the removal, with `--allow-no-floor` if the floor was
the removed key's, and do not roll back below it.

### Reaching shipyard's own Quay

On shipyard the promote worker and a render Job reach shipyard's own Quay
through the ingress gateway, since Cilium sends a connection to the
gateway's load balancer address from inside the cluster to its pods, which a
rule on a name does not match. Their rules admit the gateway's pods on 443
by TLS server name alone: `quay.<domain>` for a render Job, and that and
`temporal-grpc.<domain>` for the promote worker.

The gap: Cilium checks the server name in the ClientHello, not the HTTP
host inside the TLS session, and the gateway's HTTPS listener is a wildcard
for `*.<domain>` with one certificate, so it routes by the host a request
names. A render Job, which runs the render of any commit on main, could
open a session as `quay.<domain>` and send requests for another name on the
gateway, such as Keycloak's. It holds no credential but the candidates robot
for that, and the worker runs only code in its image. Closing it needs a
listener of its own for each name, or a check of the host against the server
name at the gateway; neither is simple, so it is open.

## Copying the worker's tokens to shipyard

Run from a machine with both clusters' kubeconfigs, as a platform owner.
`cluster` is the target cluster, whose Quay holds the organizations; shipyard
runs the worker. `domain` and `root_ca` are as in `holos/README.md`, Before
you start: the cluster's ingress domain, and the file its private root is
exported to (`holos/README.md`, The private CA). The copies are made by hand, not in git: each cluster keeps
its own secrets (Attested_Promotion, interview Q17). With `cluster=shipyard`,
`src` and `dst` are the same kubeconfig, and the copy goes from
`seabank-prj-platform` to `seabank-render` within shipyard. Copy a new
target's tokens before the change that adds it to `renderWorkers.shipyard.targets`
merges: the worker's pods mount them, and do not start without them.

```sh
cluster=marina
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem
src=$HOME/.config/holos/talos/$cluster/kubeconfig
dst=$HOME/.config/holos/talos/shipyard/kubeconfig

# The worker's namespace is the render-worker component's (docs/render-worker.md).
for s in candidates-render candidates-promote trusted-promote; do
  # --server-side: a client-side apply would copy the whole Secret, token
  # included, into the annotation kubectl.kubernetes.io/last-applied-configuration.
  KUBECONFIG=$src kubectl -n seabank-prj-platform get secret $s -o json |
    jq --arg c $cluster '{
      apiVersion, kind, type, data,
      metadata: {
        name: "\($c)-\(.metadata.name)",
        namespace: "seabank-render",
        annotations: {
          "quay.holos.run/robot": .metadata.annotations["quay.holos.run/robot"],
          "quay.holos.run/token-fingerprint": .metadata.annotations["quay.holos.run/token-fingerprint"],
          "holos.run/copied-from": "\($c)/\(.metadata.namespace)/\(.metadata.name)"
        }
      }
    }' |
    KUBECONFIG=$dst kubectl apply --server-side --field-manager=promotion-runbook -f -
done
```

The copy keeps the type, `kubernetes.io/dockerconfigjson`, and the keys,
`.dockerconfigjson`, `registry`, `username` and `token`, and the fingerprint,
and drops `quay.holos.run/robot-owner`, which names an `Organization` that is
not on shipyard.

## Telling a copy is stale

The controller changes the fingerprint whenever the token changes: when it
regenerates the token because a Secret was withdrawn, and when it finds the
token changed in Quay. A copy is current when its fingerprint is the
`Organization`'s, and its token hashes to it:

```sh
for s in candidates-render candidates-promote trusted-promote; do
  org=${s%%-*} robot=${s#*-}
  want=$(KUBECONFIG=$src kubectl -n quay get organization $org \
    -o jsonpath="{.status.robots[?(@.name==\"$org+$robot\")].tokenFingerprint}")
  have=$(KUBECONFIG=$dst kubectl -n seabank-render get secret $cluster-$s \
    -o jsonpath='{.metadata.annotations.quay\.holos\.run/token-fingerprint}')
  token=$(KUBECONFIG=$dst kubectl -n seabank-render get secret $cluster-$s \
    -o jsonpath='{.data.token}' | base64 -d)
  held="sha256:$(printf %s "$token" | sha256sum | cut -d' ' -f1)"
  if [ "$want" = "$have" ] && [ "$have" = "$held" ]; then
    echo "$cluster-$s current"
  else
    echo "$cluster-$s STALE: $cluster $want, copy $have, token $held"
  fi
done
```

A stale copy is refused by Quay, 401 at `/v2/auth`. Copy again (above).

## Rotating a token

To replace a robot's token on purpose, regenerate it in Quay with the
controller's token, then touch the delivered Secret, whose change the
controller watches, so it rewrites the Secret now rather than at its hourly
resync. Then copy it again and check.

```sh
org=candidates robot=render
tok=$(KUBECONFIG=$src kubectl -n seabank-prj-platform get secret quay-controller-token \
  -o jsonpath='{.data.token}' | base64 -d)
curl -sS --cacert $root_ca -H "Authorization: Bearer $tok" -X POST \
  https://quay.$domain/api/v1/organization/$org/robots/$robot/regenerate -o /dev/null -w '%{http_code}\n'
# 200
KUBECONFIG=$src kubectl -n seabank-prj-platform annotate secret $org-$robot \
  holos.run/rotated-at=$(date -u +%Y%m%dT%H%M%SZ) --overwrite
KUBECONFIG=$src kubectl -n quay get organization $org \
  -o jsonpath="{.status.robots[?(@.name==\"$org+$robot\")].tokenFingerprint}"
# a new fingerprint, within a minute
```

The old token stops working at once. `trusted+sync` needs no copy: the
controller rewrites its Secrets in `argocd`, `seabank-promotion` and
`kyverno`. A break-glass robot needs none either.

To rotate `trusted+sync`, set `org=trusted robot=sync` and annotate the
Secret where Kargo reads it, since this robot has none in
`seabank-prj-platform`. Then make sure that all three carry the new
fingerprint:

```sh
KUBECONFIG=$src kubectl -n seabank-promotion annotate secret trusted-sync \
  holos.run/rotated-at=$(date -u +%Y%m%dT%H%M%SZ) --overwrite
for ns in argocd seabank-promotion kyverno; do
  KUBECONFIG=$src kubectl -n $ns get secret trusted-sync \
    -o jsonpath='{.metadata.annotations.quay\.holos\.run/token-fingerprint}{"\n"}'
done
```

## The move out of the shared namespace

Until 2026-12-24 Kargo read `trusted+sync`'s credential from
`kargo-shared-resources`. Each cluster moved in two changes, with a promotion
between them. Move any other credential of Kargo's in the same way:

1. **Both.** The controller writes the credential to `seabank-promotion`
   too. Kargo looks in the `Project`'s own namespace first, so the next
   promotion runs on the new Secret, with the old one still there.
2. **The `Project`'s alone.** The controller deletes the Secret in
   `kargo-shared-resources`. It then regenerates the robot's token and
   rewrites the three that stay, so a copy of the old one is worth nothing.

Expect the old Secret to go when the root's sync reaches `quay`, and the new
token about ten seconds later. In between, Argo CD, Kyverno and Kargo can get
a 401 from Quay, and each tries again. The grant in `kargo-shared-resources`
goes last, when the sync reaches `kargo`.

On treasury, on 2026-12-24, the three Secrets had the new token 12 seconds
after the old one went. No `Application` reported an error and the
`Warehouse` stayed healthy. The next release was found, promoted and synced.

### Going back

A `Warehouse` that cannot read `trusted/apps` makes no new `Freight`, so a fix
in git does not arrive by itself. What runs goes on, and Argo CD has a Secret
of its own. The `Warehouse` says so:

```sh
kubectl -n seabank-promotion get warehouse apps \
  -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.message}{"\n"}{end}'
```

Give Kargo the credential by hand, from Argo CD's copy, in a Secret with a
name of its own. The controller refuses to write over a Secret that it did
not make, so never use the name `trusted-sync`:

```sh
kubectl -n argocd get secret trusted-sync -o json |
  jq '{
    apiVersion, kind, type,
    metadata: {
      name: "trusted-sync-by-hand",
      namespace: "seabank-promotion",
      labels: {"kargo.akuity.io/cred-type": "image"}
    },
    data: {
      username: .data.username,
      password: .data.password,
      repoURL: (.data.url | @base64d | ltrimstr("oci://") | gsub("\\."; "\\.") | "^" + . | @base64),
      repoURLIsRegex: ("true" | @base64)
    }
  }' |
  kubectl apply --server-side --field-manager=promotion-runbook -f -
kubectl -n seabank-promotion annotate warehouse apps \
  kargo.akuity.io/refresh=$(date -u +%Y%m%dT%H%M%SZ) --overwrite
```

Then fix the cause, or revert the change that broke it, and merge. Delete
`trusted-sync-by-hand` when `seabank-promotion/trusted-sync` is back: it goes
stale when the token changes.

## Run on 2026-12-08, marina

- Both `Organization`s Ready, with `RobotsReady` True: every robot holds its
  role on every repository and its Secrets are delivered. Each Secret's
  fingerprint matched its robot's in `status.robots`.
- With test repositories made private by the controller's token:
  `oras push` of a small artifact to `candidates` with `candidates+render`;
  `cosign attest --type slsaprovenance1` (cosign v3.1.6, a throwaway key, a
  signing config with no transparency log) stored the attestation as a
  referrer, listed by the referrers API, with no tag added; `oras cp -r`
  to `trusted` with `candidates+promote` and `trusted+promote` carried it,
  listed by the referrers API in `trusted`; `cosign verify-attestation`
  verified it there with `trusted+sync`. `cosign copy` did not carry it
  (Referrers, above).
- Refused: a push to `trusted` with `trusted+sync` (unauthorized) and with
  `candidates+render` (401); an anonymous pull of the artifact in
  `candidates` and in `trusted` (a token with no actions, unauthorized). An
  anonymous pull of the public `demo/echo` still worked.
- A push with `candidates+render` to a repository that did not exist was
  refused (401), which is why the repositories are declared.
- A `Warehouse` in a throwaway Kargo `Project` found the artifact in
  `trusted` as `Freight`, with the credential in
  `kargo-shared-resources`, where it was then.
- The runbook: rotated `candidates+render` (new fingerprint in a few
  seconds, old token 401), made `seabank-render` on shipyard, copied the
  three Secrets, and the check reported all three current. That copy used a
  client-side `kubectl apply`, which wrote the token into
  `last-applied-configuration` on each copy; the annotation was removed the
  same day, the fingerprints still matched, and the copy step now applies
  server-side. Each copy's token
  got its role at `/v2/auth`: `push, pull` for the two write robots, `pull`
  for `candidates+promote`.
- The test repositories, the Kargo `Project` and the cosign key were
  deleted.
