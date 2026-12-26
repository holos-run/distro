# Get an image into production

An image runs in a production project only after the platform has checked and signed it. The
check runs on the pull request that brings the image, so a team knows the answer before the
change is merged. The cluster then refuses an image that has no signature. A developer reads the first part of this guide to get a repository ready
and to know what a refusal means. A platform engineer reads the second part to turn the
check on, to make its key and to rotate it.

This guide is about [production projects](production.md) that sync from a repository of
their own. The words that it uses:

| Word | Meaning |
|---|---|
| The status | The commit status `holos/production`, which the platform writes on each open pull request to the branch of a production project. |
| Production's path | The directory of the repository that Argo CD applies to the project. |
| Production's registry | The cluster's own Quay. A project's images are below `<quay host>/<project>/`. |
| Origin | The repository and the commit that an image was built from. |
| A flaw | A known vulnerability in a package of the image. |

## Get the repository ready

You are an owner of the project and an administrator of the repository.

1. Add `.github/CODEOWNERS` to the branch, with an owner for production's path:

   ```text
   /deploy/ @my-org/release-managers
   ```

   Each owner needs write access to the repository.

2. Add a ruleset for the branch, in the repository's settings under Rules, with an
   **empty bypass list**. The platform does not count a ruleset that somebody may bypass,
   and does not count classic branch protection. It has to require:

   | Rule | Setting |
   |---|---|
   | A pull request before merging | At least 1 approval |
   | | Dismiss stale approvals when new commits are pushed, or require approval of the most recent push |
   | | Require review from Code Owners |
   | Status checks to pass | `holos/production`, with the platform's GitHub App as the source |

   GitHub offers the App as a source only after it wrote the status once. So open a pull
   request that does not touch production's path first. The status on it is good at once.

3. If your images are built in another repository, connect that one to the project too, as
   [Keep a project's resources in git](project-git.md#sync-a-repository) says. Its main
   branch needs a ruleset that requires a pull request with at least 1 approval.

A private repository has rulesets only with a paid plan of GitHub. Without them the check
refuses each change of production.

## Build an image that passes

1. Build it in a workflow of GitHub Actions that runs on the main branch, and record where
   it came from. Either of these is enough:

   - a build proof, with `actions/attest-build-provenance`;
   - a signature of `cosign` 3 without a key (`cosign sign --yes <image>@<digest>`).

   A workflow that runs on `pull_request` does not count, since the pull request brings the
   workflow itself.

2. Put the image into production's registry, by its digest. If it was signed with `cosign`
   and copied from GitHub's registry, say from where on the object that names it:

   ```yaml
   metadata:
     annotations:
       holos.run/image-source: ghcr.io/my-org/demo
   ```

3. Name it by its digest, in a pull request that changes production's path:

   ```yaml
   image: <quay host>/demo/web@sha256:<digest>
   ```

## What is checked

A pull request that changes nothing below production's path passes at once. One that does
passes only when every row holds. A new commit starts the check again.

| Check | What has to hold |
|---|---|
| Image | Each image that the path names has a digest and is in production's registry, below the project's own name. The files are plain YAML or JSON of the kinds that a project may keep in Git. |
| Origin | A build proof or a signature names the repository and the main branch of the project. An image of somebody else has to be on the platform team's list, by the name in `holos.run/image-source`. |
| Scan | Quay has scanned it, with data that is not too old. It has no high or critical flaw that somebody has fixed. Its distribution is one that the scanner knows. |
| Rules | The branch has the rules above, and `CODEOWNERS` gives an owner to each file of the path. |

The answer is in the status, and a comment on the pull request names each problem, the
image and what to do. While a scan is not done the status waits.

A flaw with a fix and no severity is listed in the comment. The platform team decides if it
stops a change too.

When all is well the platform signs each image for this one project, and stores the
signature in Quay beside the image. **An image that was signed for the project once passes
again**, so you can go back to an older image at any time by a pull request, also while the
scanner is away.

## What the cluster refuses

The cluster looks at the images again when something in a production project is made or
changed, whoever asks: Argo CD, a controller, or the platform team with `kubectl`. Each image

- is below `<quay host>/<project>/`,
- is named by its digest, and
- has the platform's signature for this project on this cluster.

It looks at each kind that is marked for git and names an image, such as a `Workload`, a
`Deployment`, a `CronJob`, a `WorkerDeployment` and the skills of an `Agent`, and at each pod.
So Argo CD shows the refusal on the object that names the image:

```text
production: project demo is production, so deployments web may not run
docker.io/library/nginx:1.29: an image has to be in the project's own registry, below
<quay host>/demo/.
```

```text
production: the platform has not checked and signed each image for project demo. Open a
pull request that names the image under the production path, and merge it when the status
holos/production is good.
```

**Open a pull request that changes production's path right after the project became
production.** The images from before the mark have no signature. They run on, but a pod that
starts again is refused. The check of that one pull request signs each image that the path
names.

What the platform runs for the project is let through with no signature: the pods of a
database or a cache, the project's proxy, and the sign-in of its route. A project cannot use
that for itself. It counts only when a controller of the platform makes the object, and only
for the images on the platform's list.

A `Workload` pulls its image with no login. So its repository in Quay has to be public, or the
sandbox does not start. The pods of a `Deployment` can use an `imagePullSecret`.

While Kyverno or Quay is down, a production project cannot change an image, and a pod of its
own that starts again is refused. Its databases start, and other projects notice nothing.

## What is not checked

- What Git had before the project was marked as production, until a pull request changes the
  path. The check then looks at each image that the path names, and not only at the new one.
- What an image does. A scan knows the packages in it, and not your own code.
- A `git` address of a skill or a plugin of an agent. The platform's list of addresses holds
  it (`agents.limits.gitSources`).
- The images of the platform, which run a `Database` or a `Cache`.
- A project that syncs from the platform's own repository (`production: {platform: true}`).
- A project of the console has no organization in the cluster's Quay yet, so an image of it
  cannot pass.

## Turn the check on

You are a platform engineer. The cluster runs Clair (`clair` in its `components`), takes
the repositories of projects, and pins `capabilities.worker`, `capabilities.repositories` and
`capabilities.projects`.

1. Give the GitHub App of the repositories the permissions **Commit statuses: Read and
   write** and **Attestations: Read**, in the settings of the App. Then accept them for each
   installation. Without the first the platform cannot write the status. Without the second
   the build proof of a private repository is not found.

2. Make the namespace and the key pair of the cluster. The private half never leaves the
   cluster, and no command prints it. `<slug>` is the platform's (`Brand.slug`):

   ```bash
   kubectl create namespace <slug>-image-signer
   ```

   ```bash
   COSIGN_PASSWORD="$(openssl rand -hex 32)" cosign generate-key-pair \
     k8s://<slug>-image-signer/image-signing-key
   ```

   It writes `cosign.pub` to the current directory.

3. Commit `cosign.pub` as `holos/image-signing-keys/<cluster>.pub`.

4. Say what the cluster asks of an image, in `holos/clusters.cue` or in the site directory:

   ```cue
   clusters: "my-cluster": imageCheck: {
   	app:     123456 // the App's ID, which its page shows
   	unknown: "report"
   	others: ["docker.io/library/nginx"]
   }
   ```

   `unknown: "refuse"` stops a change for a flaw with a fix and no severity. Most flaws of a
   program in Go or Python have no severity, so begin with `report`. `others` are the
   images of somebody else that every production project may run.

5. Pin `capabilities.signer`, render, and merge. The cluster has to run Kyverno (`kyverno` in
   its `components`). It now warns when a production project makes something with an image
   that is not signed, and refuses nothing.

6. Make sure that the program is up:

   ```bash
   kubectl --namespace <slug>-image-signer get deployment capabilities-signer
   ```

7. Give a production project time to have a pull request checked, and look for warnings.
   `kubectl` prints one for each object that would be refused, also when it only asks. Ask with
   the files of production's path. An object that is there already ends in `AlreadyExists`,
   after its warning:

   ```bash
   kubectl -n demo create --dry-run=server --recursive -f deploy/
   ```

   Then refuse such images:

   ```cue
   clusters: "my-cluster": imageCheck: enforce: true
   ```

The policy `project-production-images` looks at the registry and the digest, in the API
server. For each production project, Kyverno's policy `project-production-images-<project>`
looks at the signature. It reads the project's organization in Quay with a login of its own,
`images-<project>` in the namespace `kyverno`, which only reads. Both are in
`holos/components/console-project-root/signed_images.cue`.

In an incident, when an image has to run that nobody signed, end the mark of the project
([Make a project production](production.md#end-it)), or
[lift the webhook](bootstrap-and-break-glass.md#lifting-the-webhook) while Kyverno itself is
the problem.

The program `capabilities-signer` runs every check by itself and signs. It alone holds the
key, in a namespace of its own that no project can take, and it cannot write to GitHub. The
worker of the previews starts the check and writes the status. It holds no key.

## Rotate the key

Rotate it on purpose, or when the Secret is lost with its cluster.

1. Move the old public key, with the date of the rotation. What it signed still counts:

   ```bash
   git mv holos/image-signing-keys/<cluster>.pub \
     holos/image-signing-keys/retired/<cluster>-<yyyymmdd>.pub
   ```

2. Delete the Secret `image-signing-key`, and make the key again as in
   [Turn the check on](#turn-the-check-on), step 2. Until the last step the signer signs with
   the key that it finds, or refuses to work with a new one that Git does not name yet. A
   pull request waits for that time.

3. Commit the new `cosign.pub` as `holos/image-signing-keys/<cluster>.pub`, with step 1 in
   the same commit. Render, and merge.

4. Restart the signer, and see that it is ready. It does not start with a key whose public
   half is not in Git:

   ```bash
   kubectl --namespace <slug>-image-signer rollout restart deployment capabilities-signer
   ```

Remove a retired key from Git only when it was stolen. Each image that it signed then has to
be checked again, by a pull request that changes production's path.

## Keep the roots of trust current

The signer checks a build proof against the roots of Sigstore and GitHub in a file, so it
asks nobody on the internet for them. When either changes a root, a new proof does not verify
any more, and the comment says that it is not valid. Write the file again beside the
component that runs the signer, render, and restart it:

```bash
gh attestation trusted-root > trusted-roots.jsonl
```

## When you mark a kind for git

The check refuses a kind that it does not know. Add each kind that you mark for git to
`Capabilities.signer.fields` (`holos/components/image-signer.cue`), with the fields that name
an image, or with none. The render fails until you do. The cluster's own rules read the same
list, so they look at the kind too.

## When the platform runs a new image in projects

A controller of the platform that starts a pod in a project's namespace needs the repository
of the image on the list `Own` in
`holos/components/console-project-root/signed_images.cue`. Without it, the pod is refused in
the production projects.
