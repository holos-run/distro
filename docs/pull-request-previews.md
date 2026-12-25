---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Previews of pull requests: write a recipe

This page is for a person who works on an app. It says how to give each pull
request of its repository a preview: a running copy of the app, at a URL that
only your project's members can open. You write one file, the recipe. First an
owner of the project connects the repository
([Connect your repository](#connect-your-repository)), or your platform team does
([Connect a repository](pull-request-preview-sources.md)).

This is the capability `pull-request-previews`. The Onyx fork,
`holos-run/onyx-foss`, uses it, and its
[recipe](https://github.com/holos-run/onyx-foss/blob/holos/.holos/preview.yaml) is a
large example.

## What you need

1. **The path of the recipe** and the starts of the images that it may name. Your
   platform team gives you both. The path is `.holos/preview.yaml` unless they say
   another.
2. **A build that pushes an image for each commit** of a pull request, with the tag
   `sha-` and the commit's full ID, such as
   `ghcr.io/example/app:sha-1f0c…` with all 40 characters. The image must be
   public. In GitHub Actions the commit is
   `github.event.pull_request.head.sha`. `github.sha` is another one, a merge
   commit.
3. **The recipe**, in the repository.

## Connect your repository

You must be an owner of the project, and an administrator of the repository at
GitHub. Where your platform team does not offer this, ask them.

1. **Ask for it.** In the console, open the project, then pull request previews, and
   choose **Connect a repository**. Or make a `PreviewRepository`:

   ```yaml
   apiVersion: capabilities.holos.run/v1alpha1
   kind: PreviewRepository
   metadata:
     name: web
     namespace: my-project
   spec:
     repository: https://github.com/example/app
     baseBranch: main
     previews: 2
   ```

2. **Open the link** in the column **Next step**, or in `.status.url`. Sign in to the
   platform, and then to GitHub. This shows that you administer the repository. The
   platform keeps your account's name and number, and no password or token of yours.
3. **Install the GitHub App** if the page asks for it. An owner of the organization
   may have to approve it first.

The state is `Ready` when the repository is connected. The table says what else it
can be.

| What it says | What to do |
| --- | --- |
| Sign in to GitHub | open the link. A sign-in counts for a week, until the repository is connected |
| you are not an administrator, or the App is not installed | ask an administrator of the repository. The platform does not say which, since a repository can be private |
| waiting for the organization | an owner of the organization approves the App at GitHub |
| another project has it | that project disconnects it first. Your platform team knows which one it is |
| a limit | disconnect another repository, or ask for fewer previews |
| access was lost | give it back within a day. The previews are deleted after that |

**Argo CD can sync a connected repository** to the project too
([Keep a project's resources in git](project-git.md)).

**To disconnect it**, choose **Disconnect**, or set `disconnect: true`. This deletes
the previews in the column **Previews**, with their data. A delete of the
`PreviewRepository` does the same.

## The recipe

It is read from the pull request's own commit, so a change of the recipe takes
effect in the pull request that makes it.

```yaml
apiVersion: capabilities.holos.run/v1alpha1
kind: Recipe

workloads:
  # A workload is a set of containers that run together. They reach each other at
  # 127.0.0.1.
  - name: web
    # The port that a container serves HTTP on. It gives the workload a URL, which
    # only the project's members can open.
    port: 8080
    containers:
      - name: web
        # The image that your build made from the commit, with the tag
        # sha-<the commit's full ID>. It must be public. For an image that is the
        # same in every preview, write its digest: {pinned: <image>@sha256:<...>}.
        image: {commit: ghcr.io/example/app}
        # What the container gets, and no more.
        cpu: 250m
        memory: 256Mi
        env:
          # A plain value.
          - {name: LOG_LEVEL, value: debug}
          # The preview's own URL, for an app that writes links to itself.
          - {name: PUBLIC_URL, valueFrom: {workload: url}}
          # Where another workload is, by the name in connections below.
          - {name: API_HOST, valueFrom: {connection: {name: api, key: host}}}
          - {name: API_PORT, valueFrom: {connection: {name: api, key: port}}}
          # A value that the platform made for another workload, by the name in
          # secrets below.
          - {name: API_TOKEN, valueFrom: {secret: {name: api, key: token}}}
    # The workload is ready when a GET of the path answers with 200 to 399.
    # Without readiness it is ready when its containers run.
    readiness:
      http: {path: /healthz, port: 8080}
      timeout: 3m
    # What the containers may take, and what they call it.
    connections:
      - {name: api, from: {kind: Workload, name: api}}
    secrets:
      - {name: api, workload: api}

  - name: api
    port: 9090
    # Values that the platform makes once for the preview, 32 letters and digits
    # each.
    generated: [token]
    containers:
      - name: api
        image: {commit: ghcr.io/example/app-api}
        cpu: 250m
        memory: 256Mi
        env:
          - {name: TOKEN, valueFrom: {generated: token}}
    # The hosts outside the cluster that the containers may reach, over TLS. They
    # reach no other. The platform team says which ones a recipe may name.
    egress:
      - {host: api.example.com}

# The workload that the link in the pull request opens. It has a port.
open: web
```

- **One workload is enough** for a small app. Use a second one only for a part that
  runs apart from the first.
- **A recipe holds no secret** and names none of your project's Secrets. Use
  `generated` for a password between two workloads. For any other secret, ask your
  platform team to list it, and take it with `{name: extra, source: <its name>}`
  under `secrets`.
- **A database, a cache, a bucket or a search index** goes in the part `shared`
  ([Data that previews share](#data-that-previews-share)).
- **A model** is `modelAccess: [{name: claude, modelProvider: anthropic}]`, and a
  workload takes it with
  `connections: [{name: model, from: {kind: ModelAccess, name: claude}}]` and the
  keys `url` and `api-key`. It works where your project may use models.
- **The disk is empty again** each time the containers start.
- **Your app knows who the person is** from the headers `X-Auth-Request-Email` and
  `X-Auth-Request-Preferred-Username`. The platform takes such headers off what a
  browser sends.

## Data that previews share

A new database for each pull request would be slow, and most pull requests do not
change the schema. So previews with the same version of the schema share one set of
data. A pull request with a migration that is not merged gets a set of its own.

Your platform team first says how many sets the repository may have. Then:

1. **Let your build name the version of the schema**, in a label of an image that it
   makes for each commit. Use the revision of the newest migration and a digest of all
   of them, since a migration that someone edits keeps its revision:

   ```bash
   newest="$(ls migrations | sort | tail -1)"
   schema="${newest%%_*}.$(cat migrations/* | sha256sum | cut -c1-16)"
   docker build --label "run.holos.capabilities.schema=${schema}" -t "$image" .
   ```

   The platform reads the label. It runs nothing of the pull request to find the
   version.

2. **Add the shared part to the recipe**:

   ```yaml
   shared:
     version: {commit: ghcr.io/example/app}
     databases:
       - {name: db, version: "18", size: 1Gi}
     workloads:
       - name: setup
         containers:
           - name: setup
             image: {commit: ghcr.io/example/app}
             command: [/bin/sh, -c, "/app/migrate && echo migrations are done && exec sleep infinity"]
             cpu: 100m
             memory: 128Mi
             env:
               - {name: DATABASE_URL, valueFrom: {connection: {name: db, key: uri}}}
               - {name: DATABASE_CA, valueFrom: {connection: {name: db, key: ca.crt}}}
         connections:
           - {name: db, from: {kind: Database, name: db}, login: admin}
         readiness:
           log: {container: setup, pattern: migrations are done}
           timeout: 10m
   ```

   `caches`, `buckets` and `searchIndexes` go beside `databases`.

3. **Take the connection in the workloads of the preview**, with
   `connections: [{name: db, from: {kind: Database, name: db}}]`.

What to know:

- **A workload with `login: admin` sets the data up.** It starts first, and the other
  shared workloads start when it is ready. It must go on running when it is done, so
  let a line of its log say that it is ready.
- **A preview reads and writes data, and cannot change the schema.** Only
  `shared.workloads` may have `login: admin`. Other previews see what yours writes.
- **The database speaks TLS from the first byte.** The key `uri` says so, for libpq 17
  or later, and the client must trust the certificate in the key `ca.crt`.
- **The shared workloads run the commit that the data was made from**, which the
  comment names. For pull requests without a migration it is a commit of the base
  branch, so your change of a shared workload does not show.
- **To ask for a set of your own**, such as to try a change of a shared workload, add
  the number of your pull request: `shared: {pullRequest: 42, ...}`. It says nothing to
  other pull requests, so it does no harm when it is merged. A change of anything else
  in `shared` gives you a set of your own too.
- **Build the images of the shared part for each pull request** that has a migration or
  changes `shared`, since your own set runs them. Build the one of `version` for every
  commit.
- **The data can go at any time**, when nobody uses it for a while or when a part of it
  breaks. The setup then makes it again, so let it make all that a preview needs.

## Check the recipe before you push

With read access to `holos-run/capabilities`:

```bash
GOPRIVATE=github.com/holos-run go run github.com/holos-run/capabilities/cmd/preview-recipe@main .holos/preview.yaml
```

It names each field that is wrong. Add `--source <file>`, with your
repository's `PreviewSource` in the file, to check its limits too:

```bash
kubectl get previewsource <name> -o yaml > source.yaml
```

The limits of the cluster are checked when the preview starts. A recipe that asks
for more says so in the pull request.

## What the pull request says

One comment appears within about a minute, and is edited in place:

| The comment | What to do |
| --- | --- |
| waits for the images | Wait for your build. Look at it when it takes long |
| found no images | The build failed, pushed another tag, or the image is not public. The preview looks again every five minutes |
| waits for a free slot | Close a pull request that no longer needs its preview |
| waits for its shared data | Wait. The first preview with a new schema takes some minutes longer |
| waits for shared data, and names a limit | Close a pull request with a migration that no longer needs its preview. Its data goes some time later |
| failed, since its shared data did not get ready | The setup failed three times. Read the status of the `SharedSet` that the comment names, and the log of its setup (below). Then push a new commit |
| starts | Wait |
| Open the preview | Open the link, and sign in. It sleeps when nobody uses it, and a request wakes it |
| cannot start, the recipe is not right | Correct the field that it names, and push |
| failed | A member of the project reads the reason (below) |

A new commit replaces what runs. If its recipe is wrong or its images do not come,
the old commit stays up, and the comment has its link.

The pull request can be public, so the comment does not say why your app failed.
The status of the `Preview` does:

```bash
kubectl get hpreview
kubectl get hpreview <source>-pr-<number> -o jsonpath='{.status.message}{"\n"}'
```

`kubectl get hset` shows the sets of shared data, with their state, and
`.status.message` says why one failed. Delete a set to start again with new data.

The log of a workload is at the cluster too. The workload that the link opens has
the name of the `Preview`, and another one has its own name behind it, such as
`web-pr-42-api`. A shared one has the name of its set before its own, and from the
second try on the number of the try between them, such as `web-set-k3x9ab-2-setup`:

```bash
kubectl get --raw "/apis/logs.capabilities.holos.run/v1alpha1/namespaces/<project>/workloads/<name>/log?container=<container>&tailLines=200"
```

## Which pull requests get one

The branch must be in the repository itself, and not in a fork. The author must be
able to push to the repository, or be on the list of your platform team, such as
the bot of an agent. For any other author, a maintainer adds the label that your
platform team chose.

The preview is removed when the pull request closes, and also when it can no longer
have one, such as when the label is taken off.
