---
name: scheduled-jobs
description: Run a container at set times in a project with Kubernetes' CronJob, such as a report each night. Use it when a person wants something to run on a schedule, or asks why a scheduled run did not start or was refused.
---

# Scheduled jobs

A project runs a container at set times with Kubernetes' own `CronJob`. Its documentation holds
(https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/), within the limits below.

## Is it the right tool?

| The work | Use |
| --- | --- |
| One step that starts at set times, and may be missed once | A `CronJob` |
| Several steps that depend on each other, or a run that waits for something | A schedule of Temporal |
| A run that was missed has to be caught up | A schedule of Temporal |

The capability `temporal` says how to have Temporal. A `CronJob` can miss a run, or start one twice, so
write the work so that a second run does no harm.

## Make one

Ask the person for the project, a name, the image, the times and the time zone. Then apply this:

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: nightly-report
  namespace: my-project
spec:
  schedule: "30 2 * * *"
  timeZone: America/Los_Angeles
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      activeDeadlineSeconds: 600
      backoffLimit: 2
      template:
        metadata:
          labels:
            app.kubernetes.io/name: nightly-report
        spec:
          restartPolicy: Never
          securityContext:
            runAsNonRoot: true
            runAsUser: 65532
            seccompProfile:
              type: RuntimeDefault
          containers:
            - name: report
              image: mirror.gcr.io/library/busybox:1.37.0
              command: ["sh", "-c", "echo the report of $(date)"]
              securityContext:
                allowPrivilegeEscalation: false
                capabilities:
                  drop: ["ALL"]
              resources:
                requests: {cpu: 50m, memory: 32Mi}
                limits: {memory: 64Mi}
```

- `Forbid` leaves out a run while the last one still works. `Replace` stops the last one.
- Without `timeZone`, the times are in UTC.
- The label `provides.holos.run/schedule` is on each one. The platform sets it.

## Try it now, and see how it went

```bash
kubectl -n my-project create job --from=cronjob/nightly-report nightly-report-try
kubectl -n my-project wait job/nightly-report-try --for=condition=Complete --timeout=5m
kubectl -n my-project logs job/nightly-report-try
kubectl -n my-project delete job nightly-report-try
```

`kubectl -n my-project get cronjob` shows the last start, and `get jobs` the runs that are kept. When a
run did not start, or has no pod, read the events:
`kubectl -n my-project describe cronjob nightly-report`, and the same for its job.

## What a project may set

| Field | Rule |
| --- | --- |
| `schedule` | Five fields with one space between them, or `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`. At most 12 starts in an hour, so `*/5` is the most often. Not `@every` |
| `concurrencyPolicy` | Required: `Forbid` or `Replace` |
| `timeZone`, `suspend`, `startingDeadlineSeconds` | Free |
| `successfulJobsHistoryLimit`, `failedJobsHistoryLimit` | 3 at most |

In `jobTemplate.spec`:

| Field | Rule |
| --- | --- |
| `activeDeadlineSeconds` | Required, 21600 (six hours) at most. A run that takes longer is stopped |
| `backoffLimit`, `parallelism`, `completions` | 6, 5 and 20 at most |
| `ttlSecondsAfterFinished` | Free |

The pod obeys the restricted Pod Security Standard:

- each container and init container sets `requests` of CPU and memory and a memory limit,
  `allowPrivilegeEscalation: false` and `capabilities.drop: ["ALL"]`;
- the pod or each container sets `runAsNonRoot: true` and `seccompProfile.type: RuntimeDefault`, and
  `runAsUser` is not 0;
- `serviceAccountName` is one of the project;
- a volume is a `configMap`, a `secret`, an `emptyDir`, a `persistentVolumeClaim`, `projected` or
  `downwardAPI`;
- nothing of the node is allowed, and no node, tolerance or priority.

A refusal names each field and what to write. Tell the person what it says, and do not try another
project. In a production project the image has to pass the checks of production too.

## What a run can reach

- A Postgres, a cache or a Service of the project, as a Deployment does. Take a password from a Secret
  with `env`, and never write it in the `CronJob`.
- A `Workload` of the project, at a path that it opens to jobs (below). A call wakes an app that sleeps.
- A run is an ordinary pod. It is not in the sandbox that a `Workload` has.

## Call an app of the project

A run can call a `Workload` of the same project at a path that the `Workload` names with the way
`cluster-token`:

```yaml
spec:
  programPaths:
    - path: /jobs/nightly
      way: cluster-token
```

An owner of the project approves the path once, in the console or with the tool `approve_path`. Then read
the two values that the job needs:

```bash
kubectl -n my-project get workload web -o jsonpath='{.status.programPaths}{"\n"}{.status.url}{"\n"}{.status.connection.host}{"\n"}'
```

In the pod of the job, a projected volume has a token for `.status.url`, and the call goes to `http://` and
`.status.connection.host`:

```yaml
          containers:
            - name: call
              image: mirror.gcr.io/curlimages/curl:8.17.0
              command:
                - sh
                - -c
                - >-
                  curl -sS --fail-with-body --max-time 300 -X POST
                  -H "Authorization: Bearer $(cat /var/run/app/token)"
                  http://<.status.connection.host>/jobs/nightly
              securityContext:
                allowPrivilegeEscalation: false
                capabilities:
                  drop: ["ALL"]
              resources:
                requests: {cpu: 10m, memory: 32Mi}
                limits: {memory: 64Mi}
              volumeMounts:
                - {name: app-token, mountPath: /var/run/app, readOnly: true}
          volumes:
            - name: app-token
              projected:
                sources:
                  - serviceAccountToken:
                      path: token
                      audience: <.status.url>
                      expirationSeconds: 600
```

- The app reads who called in `X-Holos-Program-Subject` and `X-Holos-Program-Pod`, and never gets the token.
- 401 says that the path is not open yet, or that the token is wrong, often its audience. 403 says that the
  token is of another project. `.status.programPaths` tells the first two apart.
- A job can run twice, so the app has to take a call twice.

## Keep it in Git

The project's repository can hold a `CronJob`, and the same rules hold there. Leave the
`provides.holos.run` label out of it.

## Limits

A quota counts the `CronJob`s, and the CPU, the memory and the pods of the runs:

```bash
kubectl -n my-project describe resourcequota
```

When it is full, delete what the project does not need. The quota's annotation `holos.run/ask` says how
to have more.

## Stop or delete one

`kubectl -n my-project patch cronjob nightly-report -p '{"spec":{"suspend":true}}'` stops new runs. A
delete takes its runs and their logs with it, so ask the person first:

```bash
kubectl -n my-project delete cronjob nightly-report
```
