# Keep a project's resources in git

This guide is for two readers. An owner of a console project reads it to sync
the project's resources from a git repository. A platform engineer reads
[Turn it on](#turn-it-on) and [What is held](#what-is-held) to decide if
owners may do so.

A product engineer can ask the console for a resource, and the platform
broker writes it on the cluster as that person. Git is a second way to the
same resource. Both ways write one object, so you can use them together.

The words this guide uses:

| Word | Meaning |
|---|---|
| Contract kind | A namespaced kind that a platform package ships for projects to use, such as `HolosAgent`. |
| Marked for git | A contract kind that its package lets Argo CD write in a project's namespace. |
| AppProject | The Argo CD object that says what an Application may sync, from where and to where. Each project has its own, `project-<project>`. |
| Application | The Argo CD object that syncs one directory of a repository. An owner writes it. |

## Sync a repository

You must be an owner of the project, with `kubectl` access to the cluster.

1. Check that you may write an Application. For a project named `demo`:

   ```bash
   kubectl -n demo auth can-i create applications.argoproj.io
   ```

   If the answer is `no`, the platform team did not turn this on, or you are
   not an owner. Ask the platform team which repositories it allows.

2. Put the resources in a directory of a public repository, as plain YAML.
   Do not set a namespace. The directory
   [`examples/project-resources`](../examples/project-resources) is an
   example.

3. Write one Application in the project's namespace:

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
       repoURL: https://github.com/holos-run/distro
       targetRevision: main
       path: examples/project-resources
       directory:
         recurse: true
     syncPolicy:
       automated: {}
       syncOptions:
         - ServerSideApply=true
   YAML
   ```

4. Look for `Synced` and `Healthy`:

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

**If the project is released**, the sync stops at once. It starts again when
the project is claimed again before the hold ends. When the hold ends, the
Application goes with the namespace.

## Who the audit log names

A write from git is Argo CD's, not a person's. The cluster's audit log names
the account `system:serviceaccount:argocd:argocd-application-controller`. It
does not name the author of the commit. The Application's history gives the
commit, and the repository gives the author.

A write through the console is different. The audit log names the person who
asked ([Delegated writes](delegated-writes.md)).

## Turn it on

A platform engineer names the repositories in `holos/clusters.cue`, or in the
site directory:

```cue
clusters: "my-cluster": projectRepositories: ["https://github.com/my-org/*"]
```

`*` matches any characters but a slash. Argo CD reads the repositories with
no credential, so each must be public. The default is an empty list, and then
no owner can sync anything.

The setting restarts Argo CD, which then reads Applications in every
namespace.

**To mark a kind**, set `git: true` where its package declares it in
`Contracts` (`holos/components/console-project-root.cue`). Argo CD holds every
right on the cluster. So mark only a kind that lets its writer do nothing
that the project's owners cannot do themselves. `WorkerResourceTemplate` is
not marked, because its webhook asks what its writer may do.

## What is held

| What | Held by |
|---|---|
| Argo CD writes only the marked kinds in a project's namespace | The policy `kro-argocd-namespace-guard` |
| An Application syncs only the allowed repositories, into its own project's namespace, and only the marked kinds | The project's AppProject, which only KRO writes, and `kro-child-guard`, which pins its fields |
| An Application outside `argocd` is in a project's namespace, names that project's AppProject, reads plain manifests, makes no Namespace and has no finalizer | The policy `project-root-applications` |
| Argo CD writes nothing in a released project | The policy `project-root-git-writes` |
| Only an owner writes an Application | The ClusterRole `project-applications-admin`, which is part of `admin` |

**What this changes on a cluster that promotes.** There, each platform
Application syncs only an attested artifact
([The promotion registry](promotion-registry.md)). A project's own
Application is the one exception. No one attests its repository, and Argo CD
checks no signature on it. It can write only the marked kinds in its own
project, which the owners can also write with `kubectl`.
