# Make a project production

In a production project, only a change that is merged in Git changes what runs.
Nobody can change it by hand: not in the console, not with `kubectl` and not through
an agent. An owner of a project reads this guide to get a project ready and to know what
they can still do. A platform engineer reads it to set the mark, and to decide if the
rules are strict enough.

The words this guide uses:

| Word | Meaning |
|---|---|
| The mark | The label `holos.run/production: "true"` on the project's namespace. The rules follow it. |
| The source | The repository, the branch and the path that the project syncs from. |
| Marked for git | A kind that Argo CD may write in a project from the project's own repository ([Keep a project's resources in git](project-git.md)). |

## Get the project ready

You are an owner of the project.

1. Sync the project from one repository, as
   [Keep a project's resources in git](project-git.md#sync-a-repository) says. Ask for
   `previews: 0`: a production project has no previews.

2. Set the Application to delete what you delete in Git, and to put back what changed:

   ```yaml
   spec:
     syncPolicy:
       automated:
         prune: true
         selfHeal: true
       retry:
         limit: 5
         refresh: true
   ```

   `retry.refresh` makes Argo CD take your newest commit when it tries again. Without it,
   a commit that a rule refuses holds back the commit that corrects it for about 5
   minutes.

3. Give the pods of each `Deployment` the label `app.kubernetes.io/name`, in
   `spec.template.metadata.labels`.

4. Put each object that runs something in Git, or delete it. That includes each `Service`,
   `ConfigMap` and `ServiceAccount` that your app has. The mark is refused while there is one
   that Git does not have, since nobody could change it afterwards. What the platform writes
   in each project, such as the `ConfigMap` `kube-root-ca.crt`, need not be in Git.

5. Get the repository and the images ready, as
   [Get an image into production](production-images.md) says.

6. Ask the platform team for the mark. Tell them the repository, the branch and the
   path of the Application.

## Set the mark

You are a platform engineer.

1. For a project claimed in the console, add it to the cluster in
   `holos/clusters.cue`, or in the site directory:

   ```cue
   clusters: "my-cluster": productionProjects: demo: {
   	repository: "https://github.com/my-org/demo-config"
   	branch:     "main"
   	path:       "deploy"
   }
   ```

   For a project claimed in Git, say it in the claim, `holos/projects/<name>.cue`:

   ```cue
   projects: "demo": production: {
   	repository: "https://github.com/my-org/demo-config"
   	path:       "deploy"
   }
   ```

   For a claim whose manifests are all in the platform's repository
   (`holos/projects/<name>/`), write `production: {platform: true}`. Then the project
   may have no Application of its own.

2. Render, and merge the change.

3. Read what came of it:

   ```bash
   kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/production-state}{"\n"}'
   ```

   | It says | Meaning |
   |---|---|
   | `Production: …` | The mark is set, and the rules hold. |
   | `Checking: …` | The mark is set, and the project is looked at once more, 10 seconds later. |
   | `Refused: …` | The mark is not set. The text says why, and names up to 20 objects that Git does not have. The project is looked at again every 30 seconds. |

The program `capabilities-projects` looks at the project and sets the mark. Nobody else
can write it.

## End it

Take the entry out of Git, and merge the change. The mark goes, and the project's
people can write by hand again. For a project whose owners set the mark in the console,
write `productionProjects: demo: false`. Nobody can end it by hand.

To change the source, change it in Git, and then have the platform team change the
Application to match. The mark stays all the while.

## Change production

Open a pull request. The platform checks each image that the path names, and the status
`holos/production` says if it may run
([Get an image into production](production-images.md)).

Merge the change to the source's branch. Argo CD applies it within 30 seconds. To take
something away, delete its file. If it is a `Database`, its data goes too. A PostgreSQL server has a
backup (below).

To go back, revert the commit. A sync of an older commit is refused, since the branch
would no longer say what runs.

## The PostgreSQL servers are backed up

Each `Cluster` of CloudNativePG in a production project is backed up, and nobody has to set
it up. One that is there when the mark is set gets the backup then, which starts its
instances again. The server can be restored to any moment of the last 30 days, and the
backups of one that is deleted stay for 30 days. The platform team can change that number
(`databaseBackups`, `holos/clusters.cue`). **The server behind a `Database` is not backed
up.**

**See how each backup stands.** Everyone in the project can, also a viewer:

```bash
kubectl -n demo get objectstores.barmancloud.cnpg.io -o custom-columns='STORE:.metadata.name,FIRST:.status.serverRecoveryWindow.*.firstRecoverabilityPoint,LATEST:.metadata.annotations.holos\.run/backup-latest,LAST COPY:.status.serverRecoveryWindow.*.lastSuccessfulBackupTime,UNTIL:.metadata.annotations.holos\.run/backup-until'
```

| Column | What it says |
|---|---|
| `STORE` | `main-backup` is that of the server `main`, and `main-gone-<…>` that of a deleted one with this name |
| `FIRST` | The first moment that a restore can go back to |
| `LATEST` | The last moment that a restore can name. It is up to 10 minutes behind, and stays where it is while nothing is written |
| `LAST COPY` | When the last full copy was made. The first is there some minutes after the server is ready, and one is taken each night |
| `UNTIL` | When the backups of a deleted server end |

`LATEST` is `<none>` when nothing was written since the first copy. The newest state can be
restored all the same (below).

**You are told when a backup is missing.** The project has two [alerts](project-alerts.md), and
the platform team gets its own:

| Alert | When it fires |
|---|---|
| `PostgresHasNoNewBackup` | A server has no full copy of the last 26 hours, or none an hour after it was made |
| `PostgresLogNotSaved` | The log of a server did not reach the backup for 15 minutes |

They look at what is in the bucket, so they also fire when the copies were deleted there. A
server that you stopped with `cnpg.io/hibernation` and that has a copy gives none.

**To restore**, add a second `Cluster` to Git that names that store and a moment, look at the
data, and then copy back what is missing or point the app at the new server. The project's
quota keeps room for one restore. The steps are the instructions of the capability
`postgres-restore` (`holos/postgres-restore/SKILL.md`), for a person and for an agent. For a
server that is deleted, name the store `<name>-gone-<…>`. Its annotation
`holos.run/backup-until` says when it ends. A restore is refused when the project has no such
store, when the store has the backups of another server, and when the moment is before `FIRST`.

**To look at the data of a server**, forward its port with `kubectl` and sign in with the login
in its Secret. Owners and editors can, and viewers cannot. This is the one way in production,
where `exec` is refused.

**The last 5 minutes can be missing.** A server sends its log when a file of it is full, and
at least every 5 minutes while something is written. What was written after the last file
is lost with a server that is deleted. A restore to a moment that the log does not reach
yet fails, and tries again until it does. A moment after the last write is never reached:
name one up to `LATEST`, or leave out `recoveryTarget` for the newest state.

**Nobody in the project can end the backups.** A change of `spec.plugins` is put back, and the
Secret `postgres-backups`, the `ObjectStore` and the daily copy are not the project's to
write. An owner can read that Secret, and could delete files in the bucket with it. The
bucket keeps each deleted file for 7 days, which that login cannot change, so the platform
team can bring it back.

When the mark goes, the backups end, and the instances start again without them. What is
there stays for 30 days.

## What is refused, and what is not

These rules hold for each person of the project, by whatever way they come, and for the
ServiceAccounts of the project, since a person can hold a token of one.

| What | In production |
|---|---|
| Make, change or delete a kind that is marked for git | Refused |
| Make, change or delete anything else that runs or changes what runs, such as a `Job`, a `Pod`, an agent, a scaler or a Kyverno policy | Refused |
| Make, change or delete a kind that is not in this table | Refused |
| Restart: delete a pod, evict it, or scale | Refused |
| Open a shell with `exec` or `attach`, or add an ephemeral container | Refused |
| Make a token of a ServiceAccount | Refused |
| Make or delete an Application, or change its spec | Refused |
| Ask the Application to refresh or to sync the branch | Allowed |
| Read objects and logs, and forward a port | Allowed |
| Write a `Secret`, an `ExternalSecret`, a `SecretStore`, a certificate | Allowed, but for the Secret `postgres-backups` (below) |
| Write a `Role`, a `RoleBinding`, a `NetworkPolicy`, an `Ingress`, a `PodDisruptionBudget` | Allowed |
| Make a `PersistentVolumeClaim` | Allowed. To delete one is refused. |
| Publish a static site | Allowed |

A `Service`, a `ConfigMap` and a `ServiceAccount` are marked for git, so nobody writes them
by hand, and an app of the project may not write them with its own `ServiceAccount` either. An
app that needs a lock uses a `Lease`.

A tool server is an `MCPServer` in Git. ToolHive's proxy makes the `StatefulSet` and the `Service`s behind it, and
it alone may, with the token of its own pod.

A refusal says how the change gets there:

```text
production: project demo is production, so oidc:ann@example.com may not delete databases
main there by hand. A change gets there when it is merged in Git: the branch main of
https://github.com/my-org/demo-config, under deploy.
```

## The platform team's way in

The site's owners with `kubectl`, and whoever holds the cluster's own administrator
credential, are not held by these rules. A site's owner who writes through the console or
a connector is held like everybody else, so that an agent changes production for nobody.
This way in is for an incident. Argo CD puts back what Git has within
minutes, so merge the change too. The cluster's audit log has each request with the name
of its user.

The platform's own controllers go on: they make the pods, the databases and the
certificates that the project's objects ask for.

## What is held

| What | Held by |
|---|---|
| What people and the project's ServiceAccounts write | The policy `project-production` |
| Argo CD makes no `Deployment` whose pods have no name. kagent and Coder make nothing that a person asks for on their own page | The policy `project-production-from-git` |
| Only Git asks for the mark and ends it, and only `capabilities-projects` sets it | The policy `project-production-mark` |
| `capabilities-projects` changes nothing else of a namespace | The policy `project-production-marker` |
| Each PostgreSQL server has its backup, and nobody in the project writes the login | The policies `project-backups` and `project-backups-login` |
| `capabilities-backups`, which makes the backups, writes nothing else | The policy `capabilities-backups` |

They are in `holos/components/console-project-root/production.cue`, and those of the backups in
`holos/components/cloudnative-pg/project-backups.cue`. A cluster has them
when it names `projectRepositories` and pins `capabilities.projects`. On another cluster a
claim that says `production` fails the render.

**When you mark a kind for git while a project is production**, its people can no longer
write that kind by hand from the next render on. The program does not look at the project again, so
find the objects of the kind that Git does not have, and tell the owners first. They add a file with
the kind and the name of each one, and Argo CD takes it over. To get rid of one, they delete
the file again in a second commit.

**A kind that the platform adds is closed from the start.** To let people write it by
hand, add it to `ByHand` there. When you mark a kind for git, add it to
`Production.kinds` (`holos/components/production.cue`) and to `Capabilities.signer.fields`
(`holos/components/image-signer.cue`) too. The render fails until you do.

**What the rules do not hold.** They hold objects, and not what is in a database. Who can read
the login of one, an owner or an editor, can also write its data over a forwarded port, and no
pull request shows it. An owner can still release a project in the console,
which ends the sync, and can turn a capability on or raise a limit there. None of them
changes an object that Git has. When the hold of a released project ends, the platform
deletes it, with everything in it.
