---
name: postgres
description: Run a PostgreSQL server in a project with CloudNativePG's Cluster, add logins with DatabaseRole, and connect an app to it. Use it when a person wants a Postgres database, a login for one, or its address and password.
---

# Postgres

A project runs its own PostgreSQL server. It writes CloudNativePG's `Cluster`, and
`DatabaseRole` for each more login. Both are the kinds of CloudNativePG itself, so its
documentation holds (https://cloudnative-pg.io/documentation/), within the limits below.

**There are no backups yet.** Keep only data that can be made again.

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
  storage:
    size: 5Gi
```

It is ready in about two minutes:

```bash
kubectl -n my-project wait cluster.postgresql.cnpg.io/my-db --for=condition=Ready --timeout=5m
```

- The host is `my-db-rw.my-project.svc.cluster.local`, and the port 5432.
- The database is `app`. Its owner is the login `app`, which can change the schema.
- The Secret `my-db-app` has the keys `username`, `password`, `dbname`, `host`, `port` and
  `uri`. Never print their values.
- The Secret `my-db-ca` has the certificate of the server's CA, in the key `ca.crt`. It
  also has the CA's private key, so mount `ca.crt` alone.
- The label `provides.holos.run/postgres` is on each server. The platform sets it.

Only pods and `Workload`s of the project reach it. Anything else gets `server closed the connection
unexpectedly`, and so does a pod that starts before the server is ready: have the app try again.

## Connect from a Deployment

This one checks the server's certificate, and connects with TLS:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-app
  namespace: my-project
spec:
  selector:
    matchLabels: {app: my-app}
  template:
    metadata:
      labels: {app: my-app}
    spec:
      containers:
        - name: app
          image: ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie
          command: ["sh", "-c", "psql -c 'select current_user' && sleep infinity"]
          env:
            - {name: PGHOST, value: my-db-rw.my-project.svc.cluster.local}
            - {name: PGSSLMODE, value: verify-full}
            - {name: PGSSLROOTCERT, value: /etc/my-db/ca.crt}
            - name: PGDATABASE
              valueFrom: {secretKeyRef: {name: my-db-app, key: dbname}}
            - name: PGUSER
              valueFrom: {secretKeyRef: {name: my-db-app, key: username}}
            - name: PGPASSWORD
              valueFrom: {secretKeyRef: {name: my-db-app, key: password}}
          volumeMounts:
            - {name: my-db-ca, mountPath: /etc/my-db}
      volumes:
        - name: my-db-ca
          secret:
            secretName: my-db-ca
            items: [{key: ca.crt, path: ca.crt}]
```

## Connect from a Workload

A `Workload` (the capability `workloads`) names the server in `connections`, and the platform finds
the host, the port and the login:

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

- The names begin with that of the connection, in capitals. They are `$(DB_HOST)`, `$(DB_PORT)`, `$(DB_DATABASE)`,
  `$(DB_USERNAME)`, `$(DB_PASSWORD)` and `$(DB_CA_CRT)`. The `uri` of the Secret does
  not work here.
- A `Workload` cannot mount a Secret, so the command writes the certificate to a file.
- TLS has to begin with the first byte: `sslnegotiation=direct`, which needs libpq 17 or later.
- The login is that of `my-db-app`, or of the Secret that `bootstrap` names. For another login (below),
  take the user and the password from its Secret, and the rest from the connection:

```yaml
            - name: PGUSER
              valueFrom: {secretKeyRef: {name: my-db-writer, key: username}}
            - name: PGPASSWORD
              valueFrom: {secretKeyRef: {name: my-db-writer, key: password}}
```

- The `Workload` waits until the server is ready, and its `.status.message` says what is wrong. It does
  not wait for a `DatabaseRole`.
- It runs only images that the platform allows. A refusal names them.

## Add a login that writes data and cannot change the schema

Give `app` to the job that makes the schema, and this login to the app. Make its Secret first:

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

`status.applied` is `true` when the login is there, some seconds after the server is ready. Until then
an app gets `password authentication failed`, so wait for it. For one that only reads, leave out
`pg_write_all_data`. The login stays when the `DatabaseRole` is deleted, unless
`databaseRoleReclaimPolicy` is `delete`.

## What a project may set

In a `Cluster`:

- `instances`, 1 to 3. With 1, set `enablePDB: false`.
- `storage.size`, 20Gi at most. It can only grow.
- `resources`, for CPU and memory.
- `bootstrap.initdb`: `database`, `owner`, `secret`, and the encoding and locale.
- `bootstrap.recovery` with one entry in `externalClusters`, for a restore.
- `postgresql.parameters` for memory, the planner, connections, time limits, vacuum, the
  write-ahead log and what is logged. `postgresql.synchronous`. `postgresql.pg_hba` with
  the one line `hostnossl all all all reject`, which refuses a client without TLS.
- `description`, `logLevel`, `primaryUpdateMethod`, `failoverDelay`, and the time to start and
  stop: `startDelay`, `stopDelay`, `smartShutdownTimeout` and `switchoverDelay`.
- The annotation `cnpg.io/hibernation: "on"`, which stops the server and keeps its data, and
  `cnpg.io/reloadedAt`.

In a `DatabaseRole`: `cluster`, `name`, `login`, `inherit`, `createdb`, `comment`,
`connectionLimit`, `validUntil`, `passwordSecret`, `disablePassword`,
`databaseRoleReclaimPolicy`, and `inRoles` with `pg_read_all_data` and `pg_write_all_data`
alone.

The platform picks the image. No login of an app may be a superuser. But who may run commands in the
server's pod (`kubectl exec`) is its superuser there: do not change the server that way. The other kinds of CloudNativePG,
such as `Pooler`, are the platform's. A refusal names each field: tell the person.

In a project of the Holos console, only an owner writes these two kinds.

## Limits

A quota counts the servers and their storage, CPU and memory:

```bash
kubectl -n my-project describe resourcequota
```

Its annotation `holos.run/restore-room` is the part kept for a restore. When the rest is full, delete
what the project does not need, or have the limit raised: `holos.run/ask` says who does it, and how far.

A server whose name begins with `db-` can be the inside of a `Database`. Leave it alone.

## Delete a server

**The data goes with it, for good.** Ask the person first.

```bash
kubectl -n my-project delete cluster.postgresql.cnpg.io my-db
```
