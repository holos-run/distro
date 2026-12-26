---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Temporal for a claim

This guide is for a claim's owner or editor who wants to run Temporal
workflows. It goes from the one line that opts a claim in to a worker that
polls its task queue, with what each role may do and what to check when a
call is refused. [`holos/README.md`](../holos/README.md) is the reference:
its sections Temporal, Temporal's worker controller, A claim opts in to
Temporal, and Editors and viewers say how each part is built, and this guide
names the section beside each statement it takes from them. The sample
worker is [`examples/temporal-hello-worker/`](../examples/temporal-hello-worker/).

Only shipyard runs a Temporal for claims (`holos/README.md`, Temporal). marina's
is the platform's own and refuses a claim (The system instance, in the same
section). The examples use shipyard's names. Set these once, in the shell you use for the rest:

```sh
cluster=shipyard
domain=shipyard.bank.internal
root_ca=$HOME/shipyard-root-ca.pem
claim=my-project
```

You need:

- A claim on shipyard, which you own or edit, and its name in `claim`. To
  write a `WorkerDeployment`, your role in Kubernetes must be `admin` or
  `edit`: on a claim whose `ownerAccess` is `view`, owners and editors hold
  `view` and cannot (Roles, below).
- The cluster's private root in `$root_ca`, a copy a platform owner gives you
  (`holos/README.md`, The private CA). You need it before anything else:
  `kubectl` uses it to reach the cluster.
- `kubectl` signed in through Keycloak, with the context `shipyard-oidc`, and
  kubelogin installed as `kubectl-oidc_login` (`holos/README.md`, Logging in
  with kubectl). The commands below leave out `--context`, so make it current:
  `kubectl config use-context shipyard-oidc`.
- The `temporal` CLI, from temporalio/cli's releases. This guide's commands
  were checked with 1.10.0, the CLI in the admin tools image shipyard pins
  (`adminTools`, the same as in `holos/pins/estuary.cue`). In that image,
  `temporal --version` prints `temporal version 1.10.0 (Server 1.32.2, UI
  2.56.1)`. Install it one of three ways: the archive for your platform from
  the v1.10.0 release on GitHub (temporalio/cli, Releases); Temporal's
  install script, which puts it in `~/.temporalio/bin`
  (`curl -sSf https://temporal.download/cli.sh | sh -s -- --version 1.10.0`);
  or Homebrew (`brew install temporal`), which installs the latest release,
  which may be newer. Check with `temporal --version`.
- `jq`, to read tokens.

A viewer needs only the root, kubelogin, the CLI and `jq`. What a viewer
may read with `kubectl` depends on the cluster (Roles, below). They read
workflows in the UI or with the CLI.

## Opt in

Add the line `temporal: true` to the claim, in
`holos/projects/<claim>.cue`:

```cue
package projects

projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "jeff@bank.internal": _
	temporal: true
}
```

The change goes in as any change to a claim on a garage cluster does
(`holos/README.md`, Adding a project, on a garage cluster): from your fork,
run `holos/render.sh`, commit the claim and the render with a DCO sign-off
(`git commit -s`), and open a pull request on holos-run/distro. CI renders
the platform again and fails if `holos/deploy/` differs from your commit. A
platform owner reviews and merges it. Opting out goes the same way.

`cue vet` and the render refuse the claim when:

- a cluster it lands on does not take Temporal, or runs the system instance.
  Only shipyard takes it for claims.
- its name is longer than 46 characters. The namespace Job's container,
  `create-<claim>-namespace`, must fit a container name's 63.
- its name is `temporal-system`, on any cluster. Temporal reads a role on
  that namespace as a role over the whole server.

The message names the claim and the reason, such as:

```text
claimTemporal.tidepool."my-project": conflicting values "claim my-project opts in to Temporal, which needs temporal on each of its clusters and a name of at most 46 characters: cluster tidepool does not take temporal (clusters.cue, projects/)" and "my-project"
```

(`holos/README.md`, A claim opts in to Temporal.)

### What the sync makes

Once Argo CD syncs the merge, the claim has these in its own namespace
(`holos/README.md`, A claim opts in to Temporal):

| Object | What it is |
| --- | --- |
| ConfigMap `temporal` | Where to connect, below. Nothing in it is secret. |
| Secret `<claim>-temporal-token` | The workers' access token, key `token`, and the private root, key `ca.crt`. |
| Connection `temporal` (`temporal.io/v1alpha1`) | Where a `WorkerDeployment` dials, with that token and root. You read it; no claim role changes it (Roles, below). |
| Client `temporal-worker-<claim>` and Secret `temporal-worker-<claim>-oidc` | The workers' identity in Keycloak and its client secret, from which the token is made. |
| Group `/projects/<claim>/temporal/workers`, its GroupAttributes and the GroupMembership `<claim>-temporal-workers` | The roles of the workers' identity. |
| GroupAttributes `<claim>-temporal-<role>` | Your roles in Temporal, added to your token at sign-in. |

And what refreshes the token, every 5 minutes: the SecretStore
`temporal-worker`, the ExternalSecret `temporal-worker-<claim>-webhook` and
its Secret, the Webhook generator `<claim>-temporal-token`, and the
ExternalSecret `<claim>-temporal-token`.

In Temporal, the namespace Job in the namespace `temporal` makes a namespace
named for the claim, with a retention of 3 days (`holos/README.md`,
Temporal, A claim's namespace).

Check the objects:

```sh
kubectl -n $claim get configmap/temporal secret/$claim-temporal-token connection.temporal.io/temporal
```

The Temporal namespace is checked under Sign in from the CLI, below.

## Where to connect

The ConfigMap `temporal` says where everything is. On shipyard, for the claim
`temporal-smoke`:

```sh
kubectl -n $claim get configmap temporal -o yaml
```

```yaml
data:
  address: temporal-grpc.shipyard.bank.internal:443
  audience: temporal
  caConfigMap: private-ca
  caKey: ca.crt
  connection: temporal
  namespace: temporal-smoke
  tokenKey: token
  tokenSecret: temporal-smoke-temporal-token
  ui: https://temporal.shipyard.bank.internal/namespaces/temporal-smoke/workflows
```

| Key | Value |
| --- | --- |
| `namespace` | The claim's Temporal namespace, the claim's name. |
| `address` | The frontend's gRPC address, `temporal-grpc.$domain:443`, through the ingress gateway. |
| `ui` | The web UI, opened on the claim's workflows. |
| `connection` | The name of the Connection in the namespace, `temporal`. |
| `audience` | The `aud` the frontend wants in a token, `temporal`. |
| `tokenSecret`, `tokenKey` | The Secret and key that hold the workers' token. |
| `caConfigMap`, `caKey` | The ConfigMap and key that hold the private root, `private-ca` and `ca.crt`. |

The address speaks TLS with a certificate from the cluster's private CA, so a
client must trust that root. A pod reads it from the ConfigMap `private-ca`
or from the token Secret's `ca.crt`. A workstation uses `$root_ca`. The
frontend checks a token on every call. A claim's pods may reach no other
Temporal port (`holos/README.md`, A claim opts in to Temporal).

## Sign in from the CLI

Temporal takes a Keycloak access token from the client `temporal`, sent as
`Authorization: Bearer`. The CLI's `--api-key` sends it that way. kubelogin
gets the token, and `--oidc-use-access-token` makes it print the access
token, not the ID token. This function prints a current one:

```sh
tok() {
  kubectl oidc-login get-token \
    --oidc-issuer-url=https://keycloak.$domain/realms/default \
    --oidc-client-id=temporal --oidc-use-access-token \
    --certificate-authority="$root_ca" | jq -r .status.token
}
```

The first call opens the browser and listens on `localhost:8000`, and waits
until you sign in: the first command that uses `$(tok)` does not run until
then. Sign in with the realm, as for `kubectl`. In an SSH or headless
session, add `--skip-open-browser` to `get-token` in `tok`: kubelogin then
prints the URL to open on stderr, and still listens on `localhost:8000`, so
open the URL in a browser on the same machine, or forward that port
(`ssh -L 8000:localhost:8000`). Then check the claim's namespace and list its
workflows:

```sh
temporal operator namespace describe -n $claim --address temporal-grpc.$domain:443 \
  --tls-ca-path "$root_ca" --api-key "$(tok)"
temporal workflow list -n $claim --address temporal-grpc.$domain:443 \
  --tls-ca-path "$root_ca" --api-key "$(tok)"
```

`--tls` turns on by itself when `--api-key` or a TLS option is given
(`temporal options`).

**Do not use device code for `temporal`.** The realm requires PKCE of every
public client, and applies it to the device grant too. kubelogin's
`device-code` mode sends no PKCE, and Keycloak refuses it with `Missing
parameter: code_challenge_method`. Leave out `--grant-type` in `tok`, and the
browser flow sends PKCE (`holos/README.md`, Temporal, The clients). This is
about the `temporal` client's token alone. The `shipyard-oidc` context of
`kubectl` signs in with its own client, `kubectl`, through a device code, and
that works (`holos/README.md`, Logging in with kubectl).

**The token lasts five minutes.** The `temporal` client sets no lifespan of
its own
(`holos/deploy/clusters/estuary/components/temporal/client-temporal.yaml`).
So it has the realm's, five minutes, Keycloak's default, which the realm
import keeps (`holos/README.md`, The realm). kubelogin caches the token and
its refresh token. `get-token` hands back the cached token while it is good,
and renews it when it is not. So call `tok` for each command; do not save its
output. The cache keys on `--oidc-use-access-token`, so these tokens do not
mix with the `kubectl` client's (`holos/README.md`, Temporal, Checking
Temporal).

### A profile

The CLI keeps a connection in a profile, in a TOML file
(`temporal config --help`): `~/.config/temporalio/temporal.toml` on Linux,
and `~/Library/Application Support/temporalio/temporal.toml` on macOS. Put
the address, the namespace and the root there, and pass only the token:

```sh
temporal config set --profile $cluster --prop address --value temporal-grpc.$domain:443
temporal config set --profile $cluster --prop namespace --value $claim
temporal config set --profile $cluster --prop tls.server_ca_cert_path --value "$root_ca"
export TEMPORAL_PROFILE=$cluster
temporal workflow list --api-key "$(tok)"
```

Environment variables do the same, and win over the profile. Flags win over
both (`temporal options`):

| Flag | Environment variable | Profile property |
| --- | --- | --- |
| `--address` | `TEMPORAL_ADDRESS` | `address` |
| `--namespace`, `-n` | `TEMPORAL_NAMESPACE` | `namespace` |
| `--tls-ca-path` | `TEMPORAL_TLS_SERVER_CA_CERT_PATH` | `tls.server_ca_cert_path` |
| `--tls` | `TEMPORAL_TLS` | `tls` |
| `--api-key` | `TEMPORAL_API_KEY` | `api_key` |
| `--profile` | `TEMPORAL_PROFILE` | none |

The CA's variable is `TEMPORAL_TLS_SERVER_CA_CERT_PATH`, not a name built from
the flag. Keep the token out of the profile and out of `TEMPORAL_API_KEY`: it
would be stale in five minutes. The rest of this guide's CLI commands use
this profile.

## The web UI

Open `https://temporal.$domain`, or the `ui` link from the ConfigMap, and sign
in with the realm. The UI's default namespace is `temporal-system`
(`TEMPORAL_DEFAULT_NAMESPACE` in
`holos/deploy/clusters/estuary/components/temporal/deployment-temporal-web.yaml`).
Only the platform's owners read it, so the UI may open on Select a Namespace,
or on an empty list. Choose your claim's namespace, or open the `ui` link,
which goes straight to it.

The namespace list shows every claim's Temporal namespace to every member of
any of them, with its description and owner email. You see only your own
claims' workflows (`holos/README.md`, Temporal, Members and the member
authorizer).

## Roles

A claim's roles carry into Temporal as entries of the token's `permissions`
claim, `<claim>:<role>`. They carry into Kubernetes as RoleBindings in the
claim's namespace (`holos/README.md`, A claim opts in to Temporal, and
Editors and viewers):

| Member | Temporal role | Kubernetes, in `<claim>` |
| --- | --- | --- |
| Owner | `<claim>:admin` | `admin`, or `edit` or `view` as the claim's `ownerAccess` says |
| Editor | `<claim>:write` | `edit`, or `view` where `ownerAccess` is `view` |
| Viewer | `<claim>:read` | `view` on a cluster that pins `holosAuthenticator.viewers`. Elsewhere none: `kubectl` is refused with 403, with the messages below |
| The workers' token | `<claim>:worker` and `<claim>:write` | none: it is not a person |

Temporal's default authorizer compares role bits as a number: worker 1, read
2, write 4, admin 8. Each call needs read, write or admin (at Temporal
v1.32.2: `common/authorization/roles.go` and `default_authorizer.go`, and
each call's access in `common/api/metadata.go`). So, in the claim's
namespace:

- **read** lists, counts, describes and queries workflows, and reads their
  history. It describes the namespace, its search attributes and its worker
  deployments.
- **write** does all of that. It also starts, signals, updates, resets,
  cancels, terminates and deletes workflows, makes schedules and batch jobs,
  and polls task queues: `PollWorkflowTaskQueue` needs write, so a worker
  needs it.
- **admin** does all of that. It also changes the namespace
  (`UpdateNamespace`, such as its retention), adds and removes search
  attributes, and **deletes the namespace** (`OperatorService/DeleteNamespace`),
  with every workflow in it. A deleted namespace does not come back until a
  platform owner runs the namespace Job again (What the platform keeps,
  below).
- **worker** alone does nothing. The workers' token holds write as well.

In Kubernetes, owners and editors with `admin` or `edit` write
`WorkerDeployment`s and `WorkerResourceTemplate`s in the namespace. They read
the Connection, the token Secret and the client's secret. No claim role
writes a Connection, so no member can point a worker elsewhere or change its
token through the claim (`holos/README.md`, Temporal's worker controller, Who
writes them). A person who is also a platform owner holds `cluster-admin`,
and can change it, but Argo CD's self-heal puts the rendered Connection back
within seconds. The controller dials and authenticates from the Connection,
which is why the platform keeps it.

On a cluster that pins `holosAuthenticator.viewers`, a viewer reads the
namespace with `kubectl`, the logs of its pods too, and is refused each Secret
and each write (`holos/README.md`, Viewers in Kubernetes).

On a cluster without the pin, a viewer's `kubectl` is refused before it
reaches the namespace. A read's error holds:

```text
users "oidc:<name>" is forbidden: User "system:serviceaccount:seabank-authenticator:seabank-authenticator-impersonator" cannot impersonate resource "users"
```

and `kubectl apply` fails first on its schema download, with
`failed to download openapi: unknown`, before it sends the object. Both mean
the same: the viewer has no role in Kubernetes on that cluster. Read workflows in the UI or
with the CLI.

## A worker

A worker dials the address with TLS, trusting the private root, and sends a
token from the Secret `<claim>-temporal-token`. There are two ways to run
one:

- **Under the controller**, from a `WorkerDeployment`. The controller runs
  each change of its pod template as a new version, with worker versioning.
  New workflows go to the new version, while running ones finish on the old.
- **As a plain Deployment**, which you write in full, with no versioning. It
  is simpler; use it to start.

Do not run both on one task queue. Once a versioned worker's version is
current, the queue's tasks go to versioned workers, and an unversioned one
gets none (temporal-worker-controller v1.15.0,
`internal/controller/worker_controller.go`, the comment on deletion).

To move a task queue from a plain Deployment to the controller, in this
order:

1. Apply the `WorkerDeployment` (A WorkerDeployment, below), and leave the
   plain Deployment running.
2. Wait until `kubectl -n $claim get workerdeployments` shows a build ID
   under `CURRENT`. From then on the queue's tasks go to the new version.
3. Delete the plain Deployment.

In the end-to-end run in `temporal-smoke`, the versioned worker became
current while the plain one still polled the same queue, and no workflow
failed.

### The token: read the file, every call

The controller puts `TEMPORAL_API_KEY` in each container from the Secret's
`token`. That value is read once, when the pod starts. The token lasts 15
minutes (`accessTokenLifespan: 15m` on the Client
`temporal-worker-<claim>`), so a worker that uses it is refused 15 minutes
later. Do not use it.

Read the token from the file instead, for every call. The Secret is mounted
as a directory, and the kubelet keeps it current as External Secrets
refreshes it every 5 minutes. Under the controller the file is
`/etc/temporal/tls-ca/token`. The controller mounts the Connection's
`tls.caCertSecretRef` Secret at `/etc/temporal/tls-ca`, and that Secret is the
token Secret (`internal/k8s/deployments.go` at v1.15.0).

### What the controller gives a worker

Into each container of each version's pods the controller puts these
(`ApplyControllerPodSpecModifications` in `internal/k8s/deployments.go` at
v1.15.0):

| Variable | Value |
| --- | --- |
| `TEMPORAL_ADDRESS` | The Connection's `hostPort`, `temporal-grpc.$domain:443` |
| `TEMPORAL_NAMESPACE` | The `WorkerDeployment`'s `workerOptions.temporalNamespace` |
| `TEMPORAL_DEPLOYMENT_NAME` | `<namespace>/<WorkerDeployment name>`, such as `my-project/hello` |
| `TEMPORAL_WORKER_BUILD_ID` | The version's build ID, from the first container's image and a hash of the pod template |
| `TEMPORAL_API_KEY` | The token Secret's `token`, read once at start: do not use it |
| `TEMPORAL_TLS` | `true` |
| `TEMPORAL_TLS_SERVER_CA_CERT_PATH` | `/etc/temporal/tls-ca/ca.crt` |

Do not set these yourself; the controller does (its README, Worker
Configuration).

### The worker's code

The controller's docs say a worker *must* use `TEMPORAL_DEPLOYMENT_NAME` and
`TEMPORAL_WORKER_BUILD_ID` in its `worker.DeploymentOptions`
(`docs/concepts.md`, Environment Variables, at v1.15.0). With versioning on,
the Go SDK panics at registration on a workflow type that has no versioning
behavior, its own or the worker's default (`RegisterWorkflowWithOptions` in
the SDK's `internal/internal_worker.go`, v1.52.0).

This is the core of the sample worker, with its error checks. It runs under
the controller and in a plain Deployment. `TEMPORAL_TOKEN_FILE` and
`TEMPORAL_CA_FILE` are the sample's own names, for a plain Deployment, not
Temporal's:

```go
import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"strings"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func run() error {
	address := os.Getenv("TEMPORAL_ADDRESS") // temporal-grpc.$domain:443
	namespace := os.Getenv("TEMPORAL_NAMESPACE")
	tokenFile := cmp.Or(os.Getenv("TEMPORAL_TOKEN_FILE"), "/etc/temporal/tls-ca/token")
	caFile := cmp.Or(os.Getenv("TEMPORAL_CA_FILE"), os.Getenv("TEMPORAL_TLS_SERVER_CA_CERT_PATH"))

	pem, err := os.ReadFile(caFile)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return fmt.Errorf("%s holds no PEM certificates", caFile)
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}

	c, err := client.Dial(client.Options{
		HostPort:  address,
		Namespace: namespace,
		// Called for every call: the token in the file is never older than
		// the last refresh.
		Credentials: client.NewAPIKeyDynamicCredentials(func(context.Context) (string, error) {
			b, err := os.ReadFile(tokenFile)
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(b)), nil
		}),
		ConnectionOptions: client.ConnectionOptions{
			TLS: &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12},
		},
	})
	if err != nil {
		return err
	}
	defer c.Close()

	var opts worker.Options
	name, build := os.Getenv("TEMPORAL_DEPLOYMENT_NAME"), os.Getenv("TEMPORAL_WORKER_BUILD_ID")
	if name != "" && build != "" {
		opts.DeploymentOptions = worker.DeploymentOptions{
			UseVersioning: true,
			Version:       worker.WorkerDeploymentVersion{DeploymentName: name, BuildID: build},
		}
	}
	w := worker.New(c, "hello", opts)
	w.RegisterWorkflowWithOptions(Hello, workflow.RegisterOptions{
		Name:               "Hello",
		VersioningBehavior: workflow.VersioningBehaviorPinned,
	})
	w.RegisterActivityWithOptions(SayHello, activity.RegisterOptions{Name: "SayHello"})
	return w.Run(worker.InterruptCh())
}
```

The sample itself defaults the token file only when
`TEMPORAL_DEPLOYMENT_NAME` is set, and checks each setting with a message.
It also registers `SlowHello`, which sleeps for the duration it is given,
such as `{"name": "ramp", "sleep": "10m"}`, so a run stays open across a
rollout.

`VersioningBehaviorPinned` keeps a run on the version it started on until it
closes, so a rollout never replays it on other code. The controller keeps the
old version's pods until its pinned runs are done.
`VersioningBehaviorAutoUpgrade` moves a run to the current version at its
next task; it suits a workflow whose code stays compatible. Without
versioning the SDK does not send the behavior, so the same registration works
in a plain Deployment.

The same sample ran for hours as a plain Deployment in the claim
`temporal-smoke`, reading the token file this way, past many token refreshes.

### The image

Build the worker into an image for the cluster's nodes, `linux/amd64`, and
push it to the claim's Quay organization, `quay.$domain/<claim>/<image>`
(`holos/README.md`, Adding a project, on a garage cluster). The sample's
`Dockerfile` builds a static binary into a distroless image that runs as a
non-root user, with both images pinned by digest:

```sh
docker build --platform linux/amd64 -t quay.$domain/$claim/hello-worker:v1 examples/temporal-hello-worker
```

Docker must trust the root to push. Put it in
`/etc/docker/certs.d/quay.$domain/ca.crt`, or in the system's store
(`holos/README.md`, The private CA).

**Who may make what in Quay.** The claim's Quay organization has a team for
each role (`holos/README.md`, Projects, and Editors and viewers):

- Owners are in `projectowners`, the organization's admins. They create
  repositories, make robot accounts, and change any repository's
  visibility and permissions.
- Editors are in `projecteditors`, whose role is `creator`, with `write` on
  the organization's repositories. An editor creates a repository by pushing
  to a new name, and is that repository's admin. An editor cannot make robot
  accounts.
- A robot account cannot create a repository. It pushes only to one that
  exists, on which it has write.

**Signing in to push.** Quay signs people in through Keycloak alone, with no
password form (`FEATURE_DIRECT_LOGIN` false,
`holos/components/quay/quay.cue`). Quay 3.17.6, the version shipyard pins,
has `FEATURE_APP_SPECIFIC_TOKENS` on by default (`config.py` at v3.17.6), and
the platform does not turn it off. So a person makes an application token in
Quay's UI, under Account Settings, and uses it as the password of
`docker login quay.$domain` with their username. This guide has not walked
that login on shipyard. A robot's name and token, which an owner makes under
the organization's Robot Accounts, log in the same way.

So one of:

- An editor or owner pushes with their own application token. The push
  creates the repository.
- An owner creates the repository in Quay's UI first, then pushes, or gives a
  robot write on it to push with.

Push by tag, and deploy by digest:

```sh
docker push quay.$domain/$claim/hello-worker:v1
docker inspect --format '{{index .RepoDigests 0}}' quay.$domain/$claim/hello-worker:v1
```

**Pulling.** A repository a push makes is private (`CREATE_PRIVATE_REPO_ON_PUSH`
in Quay's configuration), and a pod pulls with no
credential. Either:

- Make the repository public, in its Settings in Quay's UI. A repository's
  admins may: the owners, as the organization's admins, and an editor who
  created it (`holos/README.md`, Editors and viewers). Quay allows an
  anonymous pull of a public repository (`FEATURE_ANONYMOUS_ACCESS`). The
  sample worker's repository, `temporal-smoke/hello-worker`, is public, and
  its pods pull with no pull secret.
- Or have an owner give a robot read on the repository, and make a
  `kubernetes.io/dockerconfigjson` Secret of it in the namespace with
  `kubectl create secret docker-registry`. Name it in the pod template's
  `imagePullSecrets`. A claim's own manifests cannot hold a Secret
  (`holos/README.md`, A claim's own manifests), so an owner or an editor
  makes it with `kubectl`.

### A WorkerDeployment

Owners and editors write it with `kubectl`. A claim's own manifests can hold
one only on a cluster that offers the capability `temporal`, where workers are
set up in another way ([Workers](project-capabilities.md#workers)).

This section ran end to end on shipyard on 2026-12-02, in the claim
`temporal-smoke`, applied by an editor who followed this guide alone. The
outputs below are from that run.

This one runs one pod of the image, as a non-root user. Set `image` to the
digest you pushed (Push by tag, and deploy by digest, above). The shell fills
in `$claim` and `$image`:

```sh
image=quay.$domain/$claim/hello-worker@sha256:<digest>
kubectl apply -f - <<EOF
apiVersion: temporal.io/v1alpha1
kind: WorkerDeployment
metadata:
  name: hello
  namespace: $claim
spec:
  replicas: 1
  workerOptions:
    connectionRef:
      name: temporal               # the Connection the platform renders
    temporalNamespace: $claim      # the claim's Temporal namespace
  rollout:
    strategy: AllAtOnce
  sunset:
    scaledownDelay: 1h
    deleteDelay: 24h
  template:
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: worker
          image: $image
          resources:
            requests:
              cpu: 10m
              memory: 32Mi
            limits:
              memory: 128Mi
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
EOF
```

To keep it in a file instead, write it with the claim's name in both
`namespace` and `temporalNamespace`, and the image's digest, and apply the
file with `kubectl apply -f`.

The fields come from the CRD the platform installs
(`holos/components/temporal-worker-controller-crds/vendor/0.34.0/temporal-worker-controller-crds/templates/temporal.io_workerdeployments.yaml`):

| Field | What it says |
| --- | --- |
| `workerOptions` | Required. `connectionRef.name: temporal` and `temporalNamespace: <claim>`. The Connection's token holds roles on the claim's own namespace alone, so the frontend refuses any other `temporalNamespace`. |
| `rollout.strategy` | Required. `AllAtOnce` makes a new version current once it is healthy and registered. `Progressive` ramps to it by `rollout.steps`. `Manual` leaves it for you to promote. |
| `rollout.steps` | For `Progressive`, at least one and at most 20. Each has a `rampPercentage` of 1 to 99 and a `pauseDuration` of at least `30s`. |
| `rollout.gate` | Optional. A workflow that must succeed on the new version before it is promoted. |
| `sunset` | Required, but may be `{}`. Once a version has drained, `scaledownDelay` (default `1h`) passes before its pods go to zero, and `deleteDelay` (default `24h`) before its `Deployment` is deleted. |
| `template` | A pod template, as a `Deployment`'s. Set exactly one of `template` and `deployment` (a whole `Deployment` spec). A change to it is a new version. |
| `replicas` | Pods for each live version. |

Watch it:

```sh
kubectl -n $claim get workerdeployments
# NAME    CURRENT   TARGET   RAMP %   AGE
kubectl -n $claim get deployments,pods
kubectl -n $claim describe workerdeployment hello
```

`CURRENT` and `TARGET` are build IDs, and `RAMP %` the ramp. With
`AllAtOnce`, the new version became current 10 to 20 seconds after the apply
in the end-to-end run, and `CURRENT` and `TARGET` then both held the same
build ID, such as:

```text
78f0df299b2b3e2c7bcbf275b4b395adbbda4aa40099b7235c83703537-976c
```

A build ID is the start of the image's digest, a `-`, and 4 hex digits of a
hash of the pod template. Wait until `CURRENT` shows one before you start a
workflow: until a version is current, nothing polls for it under versioning.
The `describe` shows the conditions `ConnectionHealthy` and then
`RolloutComplete`.

The controller names each version's `Deployment` from the
`WorkerDeployment`'s name, 10 hex digits of the image's digest and 10 of a
hash, `<name>-<10 hex>-<10 hex>`, such as `hello-78f0df299b-b0ed151992`, in
at most 47 characters (`ComputeVersionedDeploymentName`). Its pods count
against the claim's quota (`holos/README.md`, A claim's quota).

With the profile above, start a workflow on the task queue the worker polls:

```sh
temporal workflow execute --type Hello --task-queue hello --workflow-id hello-1 \
  --input '"Rosa"' --api-key "$(tok)"
```

To roll out new code, push a new image and change `image` to its digest. The
controller makes a new version beside the old one and makes it current. The
old version shows as `draining` while pinned runs are still open on it, and
then `drained`. Its pods stay through `scaledownDelay` after it has drained,
`1h` in the manifest above, and count against the claim's quota all that
time; its `Deployment` goes after `deleteDelay`. Lower `scaledownDelay` if the
quota is tight.

To see whether a version has drained, describe it in Temporal. The deployment
name is `<claim>/<WorkerDeployment name>`, and the build ID is the one
`kubectl get workerdeployments` showed:

```sh
temporal worker deployment describe --name $claim/hello --api-key "$(tok)"
temporal worker deployment describe-version --deployment-name $claim/hello \
  --build-id <build ID> --api-key "$(tok)"
```

The first lists the deployment's versions with their status; the second
shows one version's drainage and the task queues it polls. The
`WorkerDeployment`'s own status says the same:
`kubectl -n $claim get workerdeployment hello -o yaml`, under `status`.

To see which version ran a workflow:

```sh
temporal workflow describe -w hello-1 -o json --api-key "$(tok)" |
  jq .workflowExecutionInfo.versioningInfo
```

To list the pollers of a task queue that versioned workers poll, CLI 1.10.0
needs `--legacy-mode`; without it, `task-queue describe` does not list them:

```sh
temporal task-queue describe --task-queue hello --legacy-mode --api-key "$(tok)"
```

### A plain Deployment

There is no controller and no versioning here. You mount the token Secret and
the root yourself, and read the address and namespace from the ConfigMap. The
worker reads the token file again for every call, as above. This is the
Deployment the sample worker ran as in `temporal-smoke`, with the claim's
names:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: hello-worker
  namespace: my-project
  labels: {app: hello-worker}
spec:
  replicas: 1
  selector: {matchLabels: {app: hello-worker}}
  template:
    metadata: {labels: {app: hello-worker}}
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        seccompProfile: {type: RuntimeDefault}
      containers:
      - name: worker
        image: quay.shipyard.bank.internal/my-project/hello-worker@sha256:<digest>
        env:
        - name: TEMPORAL_ADDRESS
          valueFrom: {configMapKeyRef: {name: temporal, key: address}}
        - name: TEMPORAL_NAMESPACE
          valueFrom: {configMapKeyRef: {name: temporal, key: namespace}}
        - {name: TEMPORAL_TOKEN_FILE, value: /var/run/temporal/token}
        - {name: TEMPORAL_CA_FILE, value: /etc/temporal-ca/ca.crt}
        resources:
          requests: {cpu: 10m, memory: 32Mi}
          limits: {memory: 128Mi}
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities: {drop: [ALL]}
        volumeMounts:
        - {name: token, mountPath: /var/run/temporal, readOnly: true}
        - {name: ca, mountPath: /etc/temporal-ca, readOnly: true}
      volumes:
      - name: token
        secret: {secretName: my-project-temporal-token}
      - name: ca
        configMap: {name: private-ca}
```

Mount the Secret as a directory, not with `subPath`: the kubelet does not
update a `subPath` mount. A `Deployment` is a kind a claim's own manifests
may hold. So this one may go in `holos/projects/<claim>/` and sync from git,
or be applied with `kubectl` (`holos/README.md`, A claim's own manifests).

## Troubleshooting

Temporal says `Request unauthorized` (`PermissionDenied`) when it refuses a
token, or when a role is too small for the call. Read what a token carries:

```sh
jq -R 'split(".")[1] | gsub("-";"+") | gsub("_";"/") | @base64d | fromjson
  | {aud, azp, permissions, exp: (.exp | todate)}' <<<"$(tok)"
# {"aud": "temporal", "azp": "temporal", "permissions": ["my-project:admin"], ...}
```

A JWT's parts are base64url. `@base64d` reads them only once `-` and `_` are
turned back into `+` and `/`. For the workers' token, read the Secret:

```sh
kubectl -n $claim get secret $claim-temporal-token -o jsonpath='{.data.token}' | base64 -d |
  jq -R 'split(".")[1] | gsub("-";"+") | gsub("_";"/") | @base64d | fromjson
  | {aud, azp, permissions, lifetime: (.exp - .iat)}'
# {"aud": "temporal", "azp": "temporal-worker-my-project",
#  "permissions": ["my-project:worker", "my-project:write"], "lifetime": 900}
```

| What you see | Why | What to do |
| --- | --- | --- |
| `Request unauthorized`, a few minutes after a command worked | The token expired: a person's lasts 5 minutes | Call `tok` for each command. Do not keep a token in a variable or in `TEMPORAL_API_KEY`. |
| `Request unauthorized` on every call, and `aud` is `kubectl` | A `kubectl` ID token. The frontend wants an access token of the `temporal` client. | Use `tok`, with `--oidc-client-id=temporal` and `--oidc-use-access-token`. |
| `Request unauthorized`, and `permissions` lacks `<claim>:<role>` | The token predates the sync, or the claim does not name you | Check the claim names you. Then sign in again: `kubectl oidc-login clean` deletes kubelogin's whole token cache, which signs `kubectl` out too, and the next `tok` opens the browser. |
| `Request unauthorized` for a start, a signal or a terminate | Your role is read: you are a viewer | Ask an owner to make you an editor. |
| The namespace `<claim>` is not found, just after the sync | The namespace Job in `temporal` has not run yet | Wait a minute and run `temporal operator namespace describe -n $claim` again. A platform owner reads the Job: `kubectl -n temporal get jobs`. |
| The namespace `<claim>` is not found, long after the sync | An owner deleted it | A platform owner runs the namespace Job again (What the platform keeps, below). |
| `users "oidc:<name>" is forbidden: User "system:serviceaccount:seabank-authenticator:seabank-authenticator-impersonator" cannot impersonate resource "users"` | You are a viewer, on a cluster where a viewer has no role in Kubernetes (Roles, above). Or no claim names you | Read workflows in the UI or with the CLI, or ask an owner to make you an editor. |
| `kubectl apply` says `failed to download openapi: unknown` | The same refusal, met first when `kubectl` fetches the schema | As above. |
| `Missing parameter: code_challenge_method` | `--grant-type=device-code` in `tok`, which sends no PKCE to the `temporal` client | Leave it out, and use the browser flow. `kubectl`'s own context keeps its device code. |
| The UI says you do not have permission, or shows nothing | The UI opened on `temporal-system`, or your session's token predates the sync | Choose your namespace, or open the `ui` link. Sign out and in again. If it still refuses, decode the token as above: it holds no role. |
| A worker logs `Request unauthorized` about 15 minutes after it started | It sends `TEMPORAL_API_KEY`, fixed at start | Read `/etc/temporal/tls-ca/token` for each call (A worker, above). |
| A new worker is refused for its first few minutes | The first token can come before the roles reconcile, with empty `permissions` | Wait for the next refresh, within 5 minutes, and check the Secret's token as above (`holos/README.md`, A claim opts in to Temporal, The token). |
| Pods in `ImagePullBackOff` or `ErrImagePull` | The repository is private and the pod has no pull secret, or the image is not `linux/amd64` | `kubectl -n $claim describe pod <pod>` shows the pull's error. Make the repository public or add a pull secret (Pulling, above), or build with `--platform linux/amd64`. |
| `CURRENT` stays empty, or a version never becomes current | The pods are not ready, the worker does not use the deployment name and build ID, or the controller cannot reach Temporal | `kubectl -n $claim describe workerdeployment <name>` shows `status.conditions`, the target version's status and the events. Check the pods' logs, and the worker's code (The worker's code, above). |
| A `WorkerDeployment` stays `Terminating` | The controller cannot clean up in Temporal: the token or the Connection is gone, or old pollers have not expired yet | Wait at least 5 minutes, then describe it as above. Opting out, below, gives the order. |
| `x509: certificate signed by unknown authority` | The client does not trust the private root | Give it `ca.crt` from the token Secret or `private-ca`, or `$root_ca`. |

## What the platform keeps, and opting out

The platform owns the Connection `temporal`, the workers' Client and its
secret, the token Secret and what refreshes it, and the ConfigMap
`temporal`. No claim role changes them. A platform owner can, with
`cluster-admin`, but Argo CD's self-heal puts each back within seconds
(Roles, above). It also makes the Temporal namespace,
which an owner can change and delete (Roles, above). What you write is the
workers: `WorkerDeployment`s, and any plain Deployment.

**A deleted namespace.** The namespace Job only creates, and runs once. It
is named for a hash of the list of namespaces, so it is not run again while
that list stays the same. A platform owner runs it again by deleting the
completed Job. The `temporal` Application's self-heal makes the same Job,
which creates the namespaces that are missing (`holos/README.md`, Temporal,
A claim's namespace).

**Opting out**, or removing the claim, goes in this order
(`holos/README.md`, A claim opts in to Temporal):

1. Let pinned runs on the claim's workers close, or terminate them. Deleting
   a `WorkerDeployment` deletes its `Deployment`s, then each of its versions
   in Temporal, without waiting for them to drain (`handleDeletion` in
   `internal/controller/worker_controller.go` at v1.15.0).
2. Delete the `WorkerDeployment`s, and wait until they are gone. The
   controller's finalizer, `temporal.io/delete-protection`, holds each one,
   and the Connection, until it has cleaned up in Temporal with the claim's
   token. Temporal keeps a stopped worker's pollers for 5 minutes, so this
   may take that long.

   ```sh
   kubectl -n $claim delete workerdeployments.temporal.io --all --wait
   kubectl -n $claim get workerdeployments.temporal.io -o name    # nothing
   kubectl -n $claim get connection.temporal.io temporal -o jsonpath='{.metadata.finalizers}'; echo   # empty
   ```

3. Then set `temporal: false`, or remove the claim, through a pull request
   as for opting in. If this is done before step 2 has finished, the token
   goes first. The `WorkerDeployment`s, the Connection and the namespace then
   stay `Terminating`.

The Temporal namespace stays after opting out. The namespace Job only
creates, so nothing deletes it, nor its history. A closed workflow's history
goes after the 3 days of retention. The namespace itself stays until a
platform owner deletes it with the admin tools (`holos/README.md`, Temporal,
A claim's namespace). Opting in again finds it as it was.
