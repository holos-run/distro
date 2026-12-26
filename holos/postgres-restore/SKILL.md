---
name: postgres-restore
description: Bring back the data of a project's PostgreSQL server from its backups, such as a table that somebody dropped, rows that a bad change deleted, or a server that is gone. Use it when a person asks for lost data of a production project, or for a copy of a server at a moment.
---

# Restore a Postgres

A restore makes a **new server** beside the old one, with the data of one moment. The old server stays as it is. Then you copy back what
is missing, or move the app to the new server. Nobody has to ask the platform team.

You need `kubectl` as an owner or an editor of the project, and in a production project somebody who merges your pull request. The
example restores the server `my-db` of `my-project` as `my-db-2`.

**Say this to the person first:**

- To copy a table back loses nothing else. To move the app loses every write after the moment, in every table, unless you copy it too.
- Only a production project has backups, of the last 30 days. A `Database` has none.
- What the old server wrote in its last 5 minutes can be missing when it is deleted. So never delete it to restore it.

## 1. Find the moment

```bash
kubectl -n my-project get objectstores.barmancloud.cnpg.io -o custom-columns='STORE:.metadata.name,SERVER:.metadata.annotations.holos\.run/backup-server,FIRST:.status.serverRecoveryWindow.*.firstRecoverabilityPoint,LATEST:.metadata.annotations.holos\.run/backup-latest,UNTIL:.metadata.annotations.holos\.run/backup-until'
```

- `STORE` is `my-db-backup`, or `my-db-gone-…` for a deleted server, whose backups end at `UNTIL`.
- Take a moment from `FIRST` to `LATEST`, some seconds before the damage. The app's log says when that was. `LATEST` is up to 10 minutes
  behind: wait until it is past your moment. With no `FIRST`, look again after 30 minutes, or go on: a moment before it fails.
- With no `LATEST`, or for the newest state, leave `recoveryTarget` out.
- Write the moment with its zone, such as `2026-12-24T09:30:00Z`. The times above are UTC.

## 2. Make the new server

Give it the instances, the storage and the parameters of the old one, and `database` and `owner` as they were:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: my-db-2
spec:
  instances: 1
  enablePDB: false
  storage: {size: 5Gi}
  bootstrap:
    recovery:
      source: old
      database: app
      owner: app
      recoveryTarget: {targetTime: "2026-12-24T09:30:00Z"}
  externalClusters:
    - name: old
      plugin:
        name: barman-cloud.cloudnative-pg.io
        parameters: {barmanObjectName: my-db-backup, serverName: my-db}
```

In a production project, add it to the project's repository beside the old one, and have the pull request merged. In another one, whose backups
are from when it was production, apply it. The quota keeps room for one restore. A small server is ready in about 2 minutes:

```bash
kubectl -n my-project get clusters.postgresql.cnpg.io my-db-2 -w
```

In production the platform backs the new server up at once, with a full copy of its own.

## 3. Look at the data

Production refuses `kubectl exec`. The way to ask is a forwarded port and the server's own login, which owners and editors have and viewers do
not. Leave this running in a second terminal, and start it again when it says `lost connection`:

```bash
kubectl -n my-project port-forward service/my-db-2-rw 6432:5432
```

Then ask, read-only. Do not print the password:

```bash
export PGHOST=localhost PGUSER=app PGDATABASE=app PGSSLMODE=disable
export NEW="$(kubectl -n my-project get secret my-db-2-app -o jsonpath='{.data.password}' | base64 -d)"
PGPASSWORD="$NEW" PGOPTIONS='-c default_transaction_read_only=on' psql -p 6432 -c 'select count(*) from orders'
```

`PGSSLMODE=disable` is right here, since `kubectl` encrypts the way. For a server with the line `hostnossl all all all reject` write
`require`, and forward again after each command. `psql` and `pg_dump` have to be of version 18 or later. The image
`ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie` has both.

Is the data right? If not, take another moment (5).

## 4. Bring it back

**Either copy a table back.** This writes production's data by hand, and no pull request shows it. So tell an owner what you will write, wait for
their yes, and note it in the pull request of step 2. Forward the old server too, in a third terminal:

```bash
kubectl -n my-project port-forward service/my-db-rw 5433:5432
```

```bash
export OLD="$(kubectl -n my-project get secret my-db-app -o jsonpath='{.data.password}' | base64 -d)"
```

A table that is gone, with its indexes and its sequence:

```bash
PGPASSWORD="$NEW" pg_dump -p 6432 --table=orders --file=orders.sql
PGPASSWORD="$OLD" psql -p 5433 --single-transaction -v ON_ERROR_STOP=1 -f orders.sql
```

Rows that are gone, from a table that is there. What is there stays as it is:

```bash
PGPASSWORD="$NEW" psql -p 6432 -c "\copy orders to 'orders.csv' csv"
PGPASSWORD="$OLD" psql -p 5433 --single-transaction -v ON_ERROR_STOP=1 -c 'create temp table back (like orders)' \
  -c "\copy back from 'orders.csv' csv" -c 'insert into orders select * from back on conflict do nothing'
```

Both write all or nothing. Count the rows on port 5433, and try the app. Then delete the files, which hold the project's data.

**Or move the app to the new server.** Only merged changes do this in production:

1. Stop the app's writes, such as with `replicas: 0`. To keep what was written after the moment, copy it as above.
2. Add a `DatabaseRole` for each one of the old server, with another `metadata.name`, `cluster.name: my-db-2` and the same `passwordSecret`.
   The logins keep their passwords.
3. In the app, change the host to `my-db-2-rw…`, and the Secrets `my-db-app` and `my-db-ca` to `my-db-2-app` and `my-db-2-ca`. In a `Workload`,
   change `connections[].source.name`.
4. Start the app again.

## 5. When it fails

| What you see | Why, and what to do |
| --- | --- |
| `has no store …` | The store or the server's name is wrong. Take both from the list of step 1 |
| `goes back to …` | The moment is before `FIRST` |
| `no room in its limits` | An earlier restore, or something else, has the room. Delete it, or have the limit raised |
| It stays `Setting up primary` | Read its log, below |
| The log says `recovery ended before configured recovery target was reached` | Nothing was written after the moment, or that part of the log is not saved yet. It tries again by itself. `last completed transaction` in the log is the last moment that works now |
| The log says `no target backup found` | The moment is before the first full copy ended |

```bash
kubectl -n my-project logs -l cnpg.io/cluster=my-db-2,cnpg.io/jobRole=full-recovery -c full-recovery --tail=-1 | grep -oE 'no target backup found|recovery ended before[^"]*|last completed transaction[^"]*'
```

A server keeps the moment that it was made with. For another one, change `metadata.name` too, such as to `my-db-3`, in the same file. The
failed one goes with that change.

## 6. Clean up

**Ask the person first.** Delete the server that is not needed any more from Git: `my-db-2` after a copy, or `my-db` after a move. Its data goes, and its
backups stay for 30 days. Until then the room for another restore is taken.
