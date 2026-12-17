---
# A maintainer page: kept off holos.run (the docsite contract).

Coder here is demo scaffolding for the AI-native lifecycle demo on marina, not
part of the Holos product: the product neither installs nor names Coder or
workspaces, and installs nothing for a product feature from the platform side.
docsite: false
---

# Coder

This page is for a platform owner and for the developers who work in a
Coder workspace. It says what the `coder` component installs on marina, who
signs in to it and how, what a workspace is and where it runs, what Coder's
provisioner may do, how to push the template, and how a developer opens a
workspace, starts Onyx, pushes a branch and opens a pull request. It is part
of the AI_Native_Lifecycle_With_Coder planning project: priya.raman, an
editor of the claim `tax-assistant`, changes Onyx in a workspace, and each
pull request on the fork gets a preview stack through the Holos API.

## Coder is Coder's

Holos installs upstream [Coder](https://coder.com), its Community edition,
from Coder's own image, `ghcr.io/coder/coder`, pinned by digest. Holos does
not build, change or redistribute Coder, and does not support it: Coder is
AGPL-3.0, its source and images are Coder's, and support for Coder comes from
Coder, through its documentation, its community and its own offerings.

The component writes coderd's Deployment itself, in CUE, rather than
rendering Coder's Helm chart. Every chart the distro uses is committed under
`holos/components/<name>/vendor/<version>/` so a render needs no network
(`holos/README.md`, Components), and Coder's chart is part of Coder's AGPL
source tree, which this repository does not carry. The distro holds only its
own configuration of Coder and the template.

## What runs

The `coder` component (`holos/components/coder.cue`, `Coder`, and
`holos/components/coder/coder.cue`) renders on a cluster that names it, with
`kro` and its pin, `pins.coder`: marina alone.

| What | Name |
| --- | --- |
| Release | Coder v2.39.7, `ghcr.io/coder/coder` by index digest (`pins.coder` in `holos/pins/marina.cue`) |
| Namespace | `coder`, outside the mesh, its route on the ingress Gateway's shared listener; coderd's NetworkPolicy `coder` is its boundary |
| Agent tokens | the namespace `coder-agents`, which holds one token Secret a workspace and nothing else |
| Server | the Deployment `coder`, one replica, replaced rather than rolled; its Service `coder` on 8080 |
| URL | `https://coder.marina.bank.internal`, the access URL; no wildcard access URL |
| Database | the CloudNativePG cluster `coder-db`, one instance, 10Gi on the default class, password generated in `coder-db` |
| Sign-in | the Keycloak `Client` `coder`, confidential, its secret in `coder-oidc` |
| Workspace kind | `OnyxWorkspace`, `workspaces.holos.run/v1alpha1`, namespaced, from the `ResourceGraphDefinition` `onyx-workspace` |
| Workspaces | in the claim `tax-assistant`'s namespace, on marina's workspace pool |
| Provisioner | coderd's built-in provisioner daemons, as the ServiceAccount `coder/coder`: the `Role` `coder-provisioner` in `tax-assistant`, the `Role` `coder-provisioner-agent-tokens` in `coder-agents`, and the `ClusterRole` `coder-provisioner-crds` |

coderd trusts the platform's private root for its calls to Keycloak: the
ConfigMap `private-ca`, which trust-manager writes in every namespace, is
mounted at `/etc/holos/private-ca` and added to the image's roots with
`SSL_CERT_DIR`. Telemetry and the update check are off.

coderd is outside the mesh, and its NetworkPolicy, `coder`, is its boundary.
It admits the ingress Gateway's pods alone, on 8080, and lets coderd reach
five places: the cluster's DNS; its database, `coder-db`, on 5432; the API
server, where the provisioner writes workspaces, by Cilium's `kube-apiserver`
identity in the `CiliumNetworkPolicy` `coder-apiserver`; the ingress
Gateway on 443, through which it reaches Keycloak; and the internet on 443,
for the Terraform registry, with no private address. A workspace's agent
reaches coderd through the Gateway too, so nothing else calls it.

## Sign-in

Coder signs in through the realm `default` by OIDC alone:
`CODER_DISABLE_PASSWORD_AUTH=true`, so there is no password form and no
built-in user. Only members of these groups may sign in, by the full paths
the token's `groups` claim carries (`Coder.allowedGroups`):

- `/platform/owners`, the platform's owners, the site's owners among them;
- `/projects/tax-assistant/roles/owner`, `/editor` and `/viewer`, the
  workspace claim's people.

coderd asks for the realm's `groups` scope and reads that claim
(`CODER_OIDC_GROUP_FIELD=groups`), and `CODER_OIDC_ALLOWED_GROUPS` lists the
groups. The allow list works in the Community edition: in Coder v2.39 it is
checked in the AGPL sync, `AGPLIDPSync.ParseGroupClaims` in
`coderd/idpsync/group.go`, and only syncing the groups into Coder is a paid
feature. Anyone else in the realm gets Coder's "Not a member of an allowed
group" page. The first sign-in of an allowed user makes the user in Coder,
named for the token's `preferred_username`, such as `priya-raman`, with an
email in the site's domain, `bank.internal` (`CODER_OIDC_EMAIL_DOMAIN`).

Coder makes the first user to sign in its Owner, the role that pushes
templates and manages users. So the platform owner signs in first, right
after the first sync of the `coder` Application: open
`https://coder.marina.bank.internal` and sign in as yourself before anyone
else does. If someone else was first, have them grant you Owner in Coder's
Users page, or remove the user and start over.

## The workspace

A Coder workspace is one `OnyxWorkspace` in `tax-assistant`, which the
template writes. KRO expands it, from the `ResourceGraphDefinition`
`onyx-workspace`, into four children in the same namespace, so what a
workspace is lives in KRO, and Coder's template holds no pod spec:

- **A `Secret`**, `<name>-agent`, the build's agent token: KRO copies it
  from the Secret the template writes in `coder-agents`, which the
  `OnyxWorkspace` names in `spec.agent.tokenSecret`. The pod mounts it, and
  the Coder agent reads it through `CODER_AGENT_TOKEN_FILE`; no spec, the
  `OnyxWorkspace`'s or the pod's, carries the token.
- **A `PersistentVolumeClaim`**, `<name>-home`, on the default class
  (`ceph-rbd`), 50Gi unless the template asks for more, mounted at
  `/home/dev`. It holds the clone, the virtualenv, `node_modules`, and the
  sidecars' data under `~/.holos-workspace`. It lives as long as the
  workspace, across stops.
- **A `Pod`**, `<name>-<build>`, while `spec.running` is true. Coder's stop
  sets it false and KRO deletes the pod; Coder's start sets it true with a
  new `spec.build`, ten hex digits of the hash of the new build's token, so
  KRO makes a new pod under a new name, even while the old one is still
  terminating. A Pod rather than a Deployment: a pod's spec cannot change in
  place, and each start needs a new one anyway.
- **A `NetworkPolicy`**, `<name>`, which admits nothing to the pod and lets
  it reach the cluster's DNS, the ingress Gateway on 443, through which its
  agent dials coderd at the access URL, and the internet on 443 alone, no
  private address. git over SSH, plain HTTP and anything else are refused.

The pod's containers, every one unprivileged, with every capability dropped
and no privilege escalation:

| Container | Image | Requests | Limit |
| --- | --- | --- | --- |
| `setup`, init | Onyx's dev container | 100m, 256Mi | 1Gi |
| `dev` | `onyxdotapp/onyx-devcontainer`, the digest the fork's `.devcontainer/devcontainer.json` pins: Python 3.13, Node, uv, bun, git, `gh`, Go | 1 CPU, 6Gi | 8Gi |
| `postgres` | PostgreSQL 16, on `127.0.0.1:5432`, Onyx's default password | 250m, 1Gi | 2Gi |
| `valkey` | Valkey 8.1, on `127.0.0.1:6379`, nothing kept | 100m, 256Mi | 512Mi |
| `opensearch` | OpenSearch 3.10.1, the fork's pin, one node on `127.0.0.1:9200`, security off, 2 GiB heap | 500m, 3Gi | 4Gi |
| `model` | `ghcr.io/holos-run/onyx-model-server`, the fork's CPU build with its model in the image, on `127.0.0.1:9000` | 500m, 3Gi | 4Gi |

In all about 2.35 CPUs and 13.25 GiB requested and 18.5 GiB limited, which is
why `tax-assistant` asks for a quota of 4 CPUs, 16 GiB requested and 24 GiB
limited, and why marina's cap on a claim's memory is raised to that
(`holos/projects/tax-assistant.cue`, `claimQuota` of marina in
`holos/clusters.cue`). One workspace fits the claim's quota at a time.

`setup` runs first, as the dev user, with the volume mounted beside the
image's home rather than over it: it copies the image's dotfiles, such as
`~/.zshrc`, onto the volume where they are missing, makes the sidecars'
directories on the volume, writes a trust bundle of the image's roots and the platform's
private root, and on the first start clones
`https://github.com/holos-run/onyx-foss` at the branch `holos` into
`~/onyx`. A failed clone does not stop the workspace; clone by hand.

### Where it runs, and why

Workspaces are ordinary pods, run by runc, not Substrate actors. They run on
marina's workspace pool, `marina-workspace-1`, 8 CPUs and 32 GiB, which is
tainted `holos.run/workload=workspace:NoSchedule` and labelled
`holos.run/nodepool=workspace`: the pod tolerates the taint and selects the
label, and nothing else but the node agents lands there. A workspace is
heavy, a whole Onyx stack, and keeping it on its own node keeps it from the
general nodes the platform and the previews run on.

There is no Docker in a workspace and no privilege: Onyx's services are
sidecars in the pod, not containers a daemon starts, so nothing needs a
socket, a privileged container or `hostPath`. `sudo` does not work, since
privilege escalation is off. The pod is out of the mesh
(`istio.io/dataplane-mode: none`): its NetworkPolicy is its boundary, and
nothing calls it.

The agent's token is in a Secret in the claim's namespace, good for that
build's agent alone. The claim's editors hold `edit` there, which reads
Secrets and execs into pods, so an editor may open a shell in a teammate's
workspace, or act as its agent, within the team. A workspace is private from
everyone outside the claim, not from the claim's own editors and owners.

### Who writes a workspace

`OnyxWorkspace` is namespaced, as every new kind of the platform's is: a
workspace is a team's object, in the claim's namespace, and goes
away with it. Its API group is its own, `workspaces.holos.run`, not
`api.holos.run`, which only holos-api and KRO write.

Coder writes it, and no one else: the `ValidatingAdmissionPolicy`
`onyx-workspace-writers` admits Coder's provisioner, KRO's changes to its
own labels and finalizer, the garbage collector and the namespace
controller's deletes, and `system:masters` as the break glass. The claim's
owners, editors and viewers may read workspaces, through the `ClusterRole`
`onyx-workspace-view`, which aggregates into `view`, `edit` and `admin`, and
may not write them. Start, stop and delete a workspace in Coder.

KRO writes the children. On a cluster that names `coder`,
`KRO.ownedChildren` (`holos/components/kro.cue`) adds pods,
PersistentVolumeClaims and NetworkPolicies to KRO's children, for the
instances of `OnyxWorkspace` in `workspaces.holos.run` alone: KRO's
aggregated role covers them, and `kro-child-guard` matches every one KRO
writes, whatever instance labels it carries, an App's included, refuses one
whose instance is of any other kind, and holds each to the namespace of the
instance that owns it. KRO reads the token Secret in `coder-agents` through
its role on Secrets, and writes its copy as any child Secret. And
`KRO.platformCRDs` adds `onyxworkspaces.workspaces.holos.run` to the CRDs
`kro-crd-guard` lets KRO generate.

## The provisioner's access

Coder runs Terraform in coderd's pod, with its built-in provisioner daemons,
as coderd's ServiceAccount, `system:serviceaccount:coder:coder`. The
template's Kubernetes provider reads that ServiceAccount's token from the
pod. It has three grants, and no other:

- The `Role` `coder-provisioner` in `tax-assistant`: `get`, `list`, `watch`,
  `create`, `update`, `patch` and `delete` on `onyxworkspaces` in
  `workspaces.holos.run`. It cannot read or write a pod, a Secret or
  anything else in the claim's namespace. The coder component renders the
  `Role` and its `RoleBinding` there, as the kagent component renders its
  controller's `Role`s in a bound claim's.
- The `Role` `coder-provisioner-agent-tokens` in `coder-agents`: the same
  verbs on Secrets, for the agent token Secret of each workspace. A Role
  cannot name Secrets that do not exist yet (`create` takes no
  `resourceNames`), so the tokens have a namespace of their own, which holds
  nothing else: the provisioner reaches no Secret of the claim's, and none
  of coderd's own. Writing the token there and letting KRO copy it keeps it
  out of the `OnyxWorkspace`'s spec without giving the provisioner the
  claim's Secrets.
- The `ClusterRole` `coder-provisioner-crds`: `get`, `list` and `watch` on
  CustomResourceDefinitions, which `kubernetes_manifest` reads when it plans,
  for the schema of the kind it writes. CRDs are cluster-scoped, so this one
  grant is a `ClusterRoleBinding`; it reads, and only CRDs.

A workspace's pod, volume, NetworkPolicy and token copy are KRO's writes,
under KRO's guard.

```sh
export KUBECONFIG=~/.config/holos/talos/marina/kubeconfig
as=system:serviceaccount:coder:coder
kubectl auth can-i create onyxworkspaces.workspaces.holos.run -n tax-assistant --as=$as   # yes
kubectl auth can-i create pods -n tax-assistant --as=$as                                  # no
kubectl auth can-i get secrets -n tax-assistant --as=$as                                  # no
kubectl auth can-i create secrets -n coder-agents --as=$as                                # yes
kubectl auth can-i get secrets -n coder --as=$as                                          # no
kubectl auth can-i list customresourcedefinitions --as=$as                                # yes
kubectl auth can-i create onyxworkspaces.workspaces.holos.run -n default --as=$as         # no
```

## Pushing the template

The template is `holos/components/coder/templates/onyx/main.tf`. The render
does not read it and Argo CD does not sync it: an Owner of Coder pushes it by
hand, after the first sync and the first sign-in, and again after each change
to it. From the repository's root, with the `coder` CLI of the same release:

```sh
curl -fsSL https://coder.marina.bank.internal/install.sh | sh
coder login https://coder.marina.bank.internal
coder templates push onyx --directory holos/components/coder/templates/onyx --yes
coder templates list
```

`coder login` opens the browser for the realm's sign-in. The laptop must
trust the platform's private root (`holos/README.md`, The private CA). The
push runs `terraform init` in coderd's pod, which downloads the `coder/coder`
and `hashicorp/kubernetes` providers from the Terraform registry.

## A developer's workspace

As priya.raman, or any member of the claim's groups:

1. Open `https://coder.marina.bank.internal` and sign in through Keycloak.
2. Create a workspace from the template `onyx`, with the home volume's size
   (50 GiB unless you ask for more). The first start pulls the images, which
   takes several minutes on a new node, and clones the fork into `~/onyx`.
3. Open it: the web terminal, VS Code Desktop, or SSH, after
   `coder config-ssh`:

   ```sh
   coder config-ssh --yes
   ssh coder.<workspace>
   ```

### Starting Onyx

PostgreSQL, Valkey, OpenSearch and the model server are running already, on
`127.0.0.1`, and the dev container's environment points Onyx at them
(`OPENSEARCH_USE_SSL=false`, `FILE_STORE_BACKEND=postgres`,
`AUTH_TYPE=basic`, and Onyx's own defaults for the rest). Start the rest
yourself, each in its own terminal, as Onyx's `CONTRIBUTING.md` says:

```sh
cd ~/onyx/backend
uv sync --frozen
source .venv/bin/activate
alembic upgrade head
python ./scripts/dev_run_background_jobs.py
```

```sh
cd ~/onyx/backend
source .venv/bin/activate
uvicorn onyx.main:app --reload --port 8080
```

```sh
cd ~/onyx/web
bun install
bun run dev
```

Reach the web app on your laptop through Coder:

```sh
coder port-forward <workspace> --tcp 3000:3000
```

and open `http://localhost:3000`.

### Pushing a branch and opening a pull request

The workspace reaches GitHub over HTTPS alone. Sign in to GitHub with `gh`,
which uses the device flow and sets up git's credentials:

```sh
gh auth login --hostname github.com --git-protocol https --web
gh auth setup-git
cd ~/onyx
git switch -c my-change
git commit -am "Say what the change does"
git push -u origin my-change
gh pr create --base holos --fill
```

The pull request gets a preview stack in `tax-assistant` through the Holos
API, which its product owner reviews behind the platform's sign-in.

Stop the workspace in Coder when you are done: the pod goes away and the
home volume stays. Deleting the workspace deletes the volume too.

## Checking Coder

```sh
export KUBECONFIG=~/.config/holos/talos/marina/kubeconfig
kubectl -n coder get pods,cluster,client,externalsecret   # coder 1/1, coder-db-1 Running; Client READY True
kubectl get resourcegraphdefinition onyx-workspace        # ACTIVE
kubectl get crd onyxworkspaces.workspaces.holos.run -o jsonpath='{.spec.scope}{"\n"}'   # Namespaced
curl -s --cacert root.pem -o /dev/null -w '%{http_code}\n' https://coder.marina.bank.internal/healthz   # 200
kubectl -n tax-assistant get onyxworkspaces                # the instances, which carry KRO's labels, not the children's
kubectl -n tax-assistant get pods,pvc,networkpolicy,secrets -l app.kubernetes.io/name=onyx-workspace   # their children
kubectl -n coder-agents get secrets                        # one agent token a workspace
```

`root.pem` is the cluster's private root (`holos/README.md`, The private CA).

## After the first sync

1. Sign in to Coder as the platform owner first, which makes you Coder's
   Owner (Sign-in, above).
2. Push the template (Pushing the template, above).
3. Check that marina's workspace node is up and carries its taint and label:
   `kubectl get nodes -l holos.run/nodepool=workspace`.
4. Have the developer create a workspace and check its pod lands there:
   `kubectl -n tax-assistant get pods -o wide -l app.kubernetes.io/name=onyx-workspace`.

No secret is entered by hand: the database's password is generated, and the
OIDC client's secret is delivered by holos-controller.
