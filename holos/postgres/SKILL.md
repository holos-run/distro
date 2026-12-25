---
name: postgres
description: Run a PostgreSQL server in a project with CloudNativePG's Cluster, add logins with DatabaseRole, and connect an app to it. Use it when a person wants a Postgres database, a login for one, or its address and password.
---

# Postgres

A project runs its own PostgreSQL server. It writes CloudNativePG's `Cluster`, and
`DatabaseRole` for each more login. The documentation of CloudNativePG holds
(https://cloudnative-pg.io/documentation/), within the limits below.

**Only a production project has backups** (below). In any other, keep only data that can be made again.

## Make a server

Ask the person for the project, a name and the size. Then apply this:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: my-db
  namespace: my-project
spec:
  instances: 1
  enablePDB: false
  storage: {size: 5Gi}
```

Its condition `Ready` is `True` in about two minutes.

- The host is `my-db-rw.my-project.svc.cluster.local`, and the port 5432.
- The database is `app`. Its owner is the login `app`, which can change the schema.
- The Secret `my-db-app` has the keys `username`, `password`, `dbname`, `host`, `port` and
  `uri`. Never print their values.
- The Secret `my-db-ca` has the certificate of the server's CA, `ca.crt`, and also the CA's private key:
  mount `ca.crt` alone.

Only the project's pods and `Workload`s reach it. Anything else gets `server closed the connection
unexpectedly`, as does a pod that starts before the server is ready: have the app try again.

## Connect from a Deployment

With TLS and a check of the server's certificate:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-app
  namespace: my-project
spec:
  selector: {matchLabels: {app: my-app}}
  template:
    metadata: {labels: {app: my-app}}
    spec:
      containers:
        - name: app
          image: ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie
          command: ["sh", "-c", "psql -c 'select current_user' && sleep infinity"]
          env:
            - {name: PGHOST, value: my-db-rw.my-project.svc.cluster.local}
            - {name: PGSSLMODE, value: verify-full}
            - {name: PGSSLROOTCERT, value: /etc/my-db/ca.crt}
            - {name: PGDATABASE, valueFrom: {secretKeyRef: {name: my-db-app, key: dbname}}}
            - {name: PGUSER, valueFrom: {secretKeyRef: {name: my-db-app, key: username}}}
            - {name: PGPASSWORD, valueFrom: {secretKeyRef: {name: my-db-app, key: password}}}
          volumeMounts:
            - {name: my-db-ca, mountPath: /etc/my-db}
      volumes:
        - name: my-db-ca
          secret:
            secretName: my-db-ca
            items: [{key: ca.crt, path: ca.crt}]
```

## Connect from a Workload

A `Workload` (the capability `workloads`) names the server in `connections`:

```yaml
apiVersion: capabilities.holos.run/v1alpha1
kind: Workload
metadata:
  name: my-app
  namespace: my-project
spec:
  connections:
    - name: db
      source: {kind: Cluster, name: my-db}
  template:
    spec:
      containers:
        - name: app
          image: IMAGE
          command: ["sh", "-c", "printf %s \"$DB_CA\" > /tmp/ca.crt && psql -c 'select current_user' && sleep infinity"]
          env:
            - {name: PGSSLMODE, value: verify-full}
            - {name: PGSSLNEGOTIATION, value: direct}
            - {name: PGSSLROOTCERT, value: /tmp/ca.crt}
            - {name: PGHOST, value: $(DB_HOST)}
            - {name: PGPORT, value: $(DB_PORT)}
            - {name: PGDATABASE, value: $(DB_DATABASE)}
            - {name: PGUSER, value: $(DB_USERNAME)}
            - {name: PGPASSWORD, value: $(DB_PASSWORD)}
            - {name: DB_CA, value: $(DB_CA_CRT)}
          resources:
            limits: {cpu: 100m, memory: 128Mi}
```

- The names begin with that of the connection, in capitals. The `uri` of the Secret does not work here.
- A `Workload` cannot mount a Secret, so the command writes the certificate to a file.
- TLS has to begin with the first byte: `sslnegotiation=direct`, which needs libpq 17 or later.
- The login is that of `my-db-app`, or of the Secret that `bootstrap` names. For another login (below),
  take the user and the password from its Secret, and the rest from the connection:

```yaml
            - {name: PGUSER, valueFrom: {secretKeyRef: {name: my-db-writer, key: username}}}
            - {name: PGPASSWORD, valueFrom: {secretKeyRef: {name: my-db-writer, key: password}}}
```

- The `Workload` waits until the server is ready, and not for a `DatabaseRole`. `.status.message` says what
  is wrong. It runs only images that the platform allows.

## Add a login that writes data and cannot change the schema

The job that makes the schema uses `app`, and the app this login. Make its Secret first:

```bash
kubectl -n my-project create secret generic my-db-writer --type=kubernetes.io/basic-auth \
  --from-literal=username=writer --from-literal=password="$(openssl rand -hex 24)"
```

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: DatabaseRole
metadata:
  name: my-db-writer
  namespace: my-project
spec:
  cluster:
    name: my-db
  name: writer
  login: true
  inRoles: [pg_read_all_data, pg_write_all_data]
  passwordSecret:
    name: my-db-writer
```

Wait until `status.applied` is `true`: before that an app gets `password authentication failed`. For one that only reads, leave out
`pg_write_all_data`. The login outlives the `DatabaseRole`, unless
`databaseRoleReclaimPolicy` is `delete`.

## Backups and restore

In a project whose namespace has the label `holos.run/production: "true"`, the platform backs up each
`Cluster`. Do not write `spec.plugins`. It can go back to any moment of the last 30 days, except the last 5 minutes. The `ObjectStore` `my-db-backup` has the first moment and the last full copy in its status. Those of a deleted server stay 30 days, in `my-db-gone-…`.

A restore makes a new server beside the old one, through Git. Then point the app at it:

```yaml
spec:
  # instances, enablePDB, storage
  bootstrap:
    recovery:
      source: old
      database: app
      owner: app
      recoveryTarget: {targetTime: "2026-12-24T09:30:00Z"}  # leave out for the newest
  externalClusters:
    - name: old
      plugin:
        name: barman-cloud.cloudnative-pg.io
        parameters: {barmanObjectName: my-db-backup, serverName: my-db}
```

Never write or delete the Secret `postgres-backups`. A `Database` has no backups.

## What a project may set

In a `Cluster`:

- `instances`, 1 to 3. With 1, set `enablePDB: false`.
- `storage.size`, 20Gi at most. It can only grow.
- `resources`. `bootstrap.initdb`: `database`, `owner`, `secret`, and the encoding and locale.
- `postgresql.parameters` for memory, the planner, connections, time limits, vacuum, the
  write-ahead log and what is logged. `postgresql.synchronous`. `postgresql.pg_hba` with
  the one line `hostnossl all all all reject`, which refuses a client without TLS.
- `description`, `logLevel`, `primaryUpdateMethod`, `failoverDelay`, `startDelay`, `stopDelay`,
  `smartShutdownTimeout` and `switchoverDelay`.
- The annotation `cnpg.io/hibernation: "on"`, which stops the server and keeps its data.

In a `DatabaseRole`: all but `superuser`, `createrole`, `replication`, `bypassrls` and `clientCertificate`.
`inRoles` takes `pg_read_all_data` and `pg_write_all_data` alone.

The platform picks the image. No login of an app may be a superuser. Do not change the server with `kubectl exec`.
The other kinds of CloudNativePG, such as `Pooler`, are the platform's. A refusal names each field: tell the person.

In a project of the Holos console, only an owner writes these kinds.

## Limits

A quota (`kubectl -n my-project describe resourcequota`) counts the servers and their storage, CPU and memory.
Its annotation `holos.run/restore-room` is the part kept for a restore. When the rest is full, delete
something, or have the limit raised: `holos.run/ask` says who does it.

A server named `db-…` can be the inside of a `Database`. Leave it alone.

## Delete a server

**The data goes with it**, for good where there is no backup. Ask the person first.

```bash
kubectl -n my-project delete cluster.postgresql.cnpg.io my-db
```
