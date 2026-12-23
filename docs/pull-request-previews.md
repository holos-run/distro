---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Previews of pull requests: write a recipe

This page is for a person who works on an app. It says how to give each pull
request of its repository a preview: a running copy of the app, at a URL that
only your project's members can open. You write one file, the recipe. Your
platform team first connects the repository to your project
([Connect a repository](pull-request-preview-sources.md)).

This is the capability `pull-request-previews`. It is apart from the older
[PR previews](pr-previews.md) of the Onyx fork.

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
- **A recipe can have no database, no cache and no model yet.** The fields `shared`
  and `modelAccess` are refused.
- **The disk is empty again** each time the containers start.
- **Your app knows who the person is** from the headers `X-Auth-Request-Email` and
  `X-Auth-Request-Preferred-Username`. The platform takes such headers off what a
  browser sends.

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

The log of a workload is at the cluster too. The workload that the link opens has
the name of the `Preview`, and another one has its own name behind it, such as
`web-pr-42-api`:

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
