# Keep a project's resources in git

This guide is for two readers. An owner of a project reads it to sync the
project's resources from a git repository, which may be private. The project may
be claimed in the console or in git. A platform engineer reads
[Turn it on](#turn-it-on) and [What is held](#what-is-held) to decide if
owners may do so.

A product engineer can ask the console for a resource, or write it with
`kubectl`. Git is one more way to the same resource. All ways write one object,
so you can use them together.

The words this guide uses:

| Word | Meaning |
|---|---|
| Marked for git | A kind that Argo CD may write in a project's namespace from the project's own repository. |
| Connected repository | A GitHub repository that an owner of the project asked for, and that somebody who administers it agreed to. |
| AppProject | The Argo CD object that says what an Application may sync, from where and to where. The one for the owners of a project is `project-<project>`. |
| Application | The Argo CD object that syncs one directory of a repository. An owner writes it. |

## Sync a repository

You must be an owner of the project, with `kubectl` access to the cluster.

1. Check that you may write an Application. For a project named `demo`:

   ```bash
   kubectl -n demo auth can-i create applications.argoproj.io
   ```

   If the answer is `no`, the platform team did not turn this on, or you are
   not an owner. Ask the platform team which repositories it allows.

2. Connect the repository. It must be on GitHub, and you or a colleague must
   administer it there. A repository that is connected for
   [previews](pull-request-previews.md#connect-your-repository) needs no more.
   For one with no previews, ask for zero:

   ```bash
   kubectl apply -f - <<'YAML'
   apiVersion: capabilities.holos.run/v1alpha1
   kind: PreviewRepository
   metadata:
     name: config
     namespace: demo
   spec:
     repository: https://github.com/holos-run/demo-config
     previews: 0
   YAML
   kubectl -n demo get previewrepository config -o jsonpath='{.status.message}{"\n"}'
   ```

   Open the link in the message, and sign in to GitHub there. Install the GitHub
   App for the repository if the page asks for it. Go on when the state is
   `Ready`:

   ```bash
   kubectl -n demo wait previewrepository config --for=jsonpath='{.status.state}'=Ready
   ```

3. Put the resources in a directory of the repository, as plain YAML.
   Do not set a namespace. The directory
   [`examples/project-resources`](../examples/project-resources) is an
   example.

4. Write one Application in the project's namespace. `repoURL` is the address
   that GitHub shows, with no `.git`:

   ```bash
   kubectl apply -f - <<'YAML'
   apiVersion: argoproj.io/v1alpha1
   kind: Application
   metadata:
     name: resources
     namespace: demo
   spec:
     project: project-demo
     destination:
       server: https://kubernetes.default.svc
       namespace: demo
     source:
       repoURL: https://github.com/holos-run/demo-config
       targetRevision: main
       path: deploy
       directory:
         recurse: true
     syncPolicy:
       automated: {}
       syncOptions:
         - ServerSideApply=true
   YAML
   ```

5. Look for `Synced` and `Healthy`:

   ```bash
   kubectl -n demo get applications.argoproj.io resources
   ```

Argo CD reads the repository every 30 seconds.

**`directory.recurse: true` is required.** It makes Argo CD read the files as
they are. Helm, Kustomize, plugins and Jsonnet parameters are refused.

**If git and the console set different values**, the last writer wins. With
`automated: {}`, Argo CD writes again only when git changes. With
`selfHeal: true`, Argo CD puts git's value back each time.

**If you delete a file**, the resource stays, unless you set
`automated: {prune: true}`. If you delete the Application, its resources
stay.

**The kinds that you can sync** are a list, `namespaceResourceWhitelist` in the
AppProject: a `Deployment`, and the kinds of the capabilities that the cluster
offers, such as `CronJob` with `scheduled-jobs`. A file of another kind stops the whole sync, and the Application says
`resource :ConfigMap is not permitted in project project-demo`. Write that one with
`kubectl`.

**Two projects can sync from one repository**, such as a test project and its
production project. Connect it in each of them, with `previews: 0` in one or both.

**If the access is lost**, since you no longer administer the repository, the
GitHub App is taken off it or the request is disconnected, the sync stops. What
was synced stays and runs.

**If the project is released**, the sync stops at once. It starts again when
the project is claimed again before the hold ends. When the hold ends, the
Application goes with the namespace.

**To let only Git change the project**, make it production
([Make a project production](production.md)).

## Who the audit log names

A write from git is Argo CD's, not a person's. The cluster's audit log names
the account `system:serviceaccount:argocd:argocd-application-controller`. It
does not name the author of the commit. The Application's history gives the
commit, and the repository gives the author.

A write through the console is different. The audit log names the person who
asked ([Delegated writes](delegated-writes.md)).

## Turn it on

1. Set up the program that connects repositories
   ([Let owners connect repositories](pull-request-preview-sources.md#let-owners-connect-repositories)).
   Offer the capability `pull-request-previews` to each project that may connect
   one, since its rules hold who writes a `PreviewRepository`. A project that was
   claimed in the console can connect a repository for Argo CD, and can run no
   preview.

2. Name the repositories in `holos/clusters.cue`, or in the site directory:

   ```cue
   clusters: "my-cluster": projectRepositories: ["https://github.com/my-org/*"]
   ```

   `*` matches any characters but a slash. This is the list of what a project
   **may connect**. It gives no project a repository. The default is an empty
   list, and then no owner can sync anything.

The setting restarts Argo CD, which then reads Applications in every
namespace.

**What Argo CD gets.** `capabilities-repositories` writes the exact address of each
connected repository in the AppProject of its project, and a Secret with a token.
The token reads that one repository, does nothing else, and lives for an hour. Argo
CD uses it for that AppProject alone.

**The exact address is what keeps projects apart**, and not the token. Argo CD
keeps the files of a private repository in its cache. It gives them to each
project whose AppProject allows the address, as soon as an Application there names
the commit. So never put a pattern in an AppProject of a project.

**A repository that the platform team connects in Git**, with
`capabilities: previews: projects`, counts as connected. The owners of that project can
sync it.

**To mark a kind**, set `git: true` where its package declares it in
`Contracts`, or add it to `GitKinds` when the console does not write it (both are in
`holos/components/console-project-root.cue`), and add it to `Production.kinds`
(`holos/components/production.cue`). Argo CD holds every
right on the cluster. So mark only a kind that lets its writer do nothing
that the project's owners cannot do themselves. `WorkerResourceTemplate` is
not marked, because its webhook asks what its writer may do.

## What is held

| What | Held by |
|---|---|
| Argo CD writes only the marked kinds in the namespace of a project claimed in the console | The policy `kro-argocd-namespace-guard` |
| An Application syncs only the project's connected repositories, into its own project's namespace, and only the marked kinds | The AppProject `project-<project>` |
| The AppProject allows nothing else | `kro-child-guard`, for a project claimed in the console, where KRO writes all but the addresses. `capabilities-repositories-sync-appprojects`, for the program, which writes the addresses, and the whole object for a project claimed in git |
| A token of Argo CD's is for one project and one repository | The policy `capabilities-repositories-sync-secrets`. The program can write its own Secrets in `argocd`, and read none |
| An Application outside `argocd` is in a project's namespace, names that project's AppProject, reads plain manifests, makes no Namespace and has no finalizer | The policy `project-root-applications` |
| Argo CD writes nothing in a released project | The policy `project-root-git-writes` |
| Only an owner writes an Application | The ClusterRole `project-applications-admin`, which is part of `admin` |

**What this changes on a cluster that promotes.** There, each platform
Application syncs only an attested artifact
([The promotion registry](promotion-registry.md)). A project's own
Application is the one exception. No one attests its repository, and Argo CD
checks no signature on it. It can write only the marked kinds in its own
project, which the owners can also write with `kubectl`.
