---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Alerts of a project

This page is for a project's owners and editors, on a cluster with `prometheus-projects`. It says
which alerts the project has and how to be told of them. The last part is for the platform team.
The kinds are the Prometheus Operator's own, so its
[documentation](https://prometheus-operator.dev/docs/developer/alerting/) applies, with the limits
below. How it is built is in `holos/README.md`, The alerts of the projects.

## What is there without any work

| Alert | When it fires |
| --- | --- |
| `ContainerCrashes` | A container of a pod restarted three times in an hour, or three times in all and Kubernetes now waits before the next start |
| `PodCannotStart` | A pod waited for five minutes, for its image, its configuration, a volume or room on a node |
| `DeploymentHasTooFewPods`, `StatefulSetHasTooFewPods` | For five minutes the cluster refused pods, such as for a limit of the project |
| `AppCrashed` | An app on Agent Substrate crashed in the last ten minutes, most often since it needed more memory than it may have |
| `PostgresHasNoNewBackup`, `PostgresLogNotSaved` | In a production project, a PostgreSQL server is not [backed up](production.md#the-postgresql-servers-are-backed-up) |

The project's [dashboard](project-dashboards.md) shows them, and those of the project's own
[rules](project-metrics.md#rules). The first of a group reaches the receivers within ten minutes, and one more of the same
group up to five minutes later. A project has at most 20 alerts of each of these at a time.

An app on Agent Substrate that ends by itself, or that never started, gives no alert: no metric
says so. The status of its `Workload` does.

## Be told of them

An `AlertmanagerConfig` says who hears of the alerts. The platform team decides which hosts an
alert may go to. This example is whole, for a cluster where `hooks.example.com` is one:

```yaml
apiVersion: monitoring.coreos.com/v1alpha1
kind: AlertmanagerConfig
metadata:
  name: team
spec:
  route:
    receiver: team
    groupBy: [alertname]
  receivers:
    - name: team
      webhookConfigs:
        - url: https://hooks.example.com/alerts
```

It counts from about a minute later. It hears of the alerts of its own project and of no other.
No label that a rule writes changes that: the platform writes the project over the labels
`holos_project` and `namespace`.

A host that is not open is refused:

```text
the alerts may not go to the host hooks.example.net: spec.receivers[].webhookConfigs[].url may be
https://hooks.example.com, with a path of letters, digits and signs after it, and at most 500
characters in all. Ask the platform team.
```

To see that the operator took the object, read its status:

```sh
kubectl -n <project> describe alertmanagerconfigs team
```

### Keys

A Slack address, a key of PagerDuty, a password and a secret web address belong in a Secret. Its name is
`alert-receivers`, and a receiver can name no other:

```sh
kubectl -n <project> create secret generic alert-receivers --from-file=slack=<file with the address>
```

```yaml
  receivers:
    - name: team
      slackConfigs:
        - apiURL: {name: alert-receivers, key: slack}
          channel: "#alerts"
          sendResolved: true
```

The Secret has at most 10 keys with 1000 characters in each, and `{{` in none. The platform reads this one Secret of the
project, and no other. **A host in the Secret that is not open is not refused**, since the rules do not
see it. The message fails, and the query below shows it.

### What a receiver may have

| Kind | Fields |
| --- | --- |
| `webhookConfigs` | `url`, or `urlSecret` for a key of the Secret. `maxAlerts` up to 100. `httpConfig.authorization.credentials` for a token |
| `slackConfigs` | `apiURL`, a key of the Secret. `channel` |
| `pagerdutyConfigs` | `routingKey`, a key of the Secret. `severity` |
| `emailConfigs` | `to`, at most 5 addresses. `from`, `smarthost`. `authUsername` with `authPassword`, a key of the Secret |

Each has `sendResolved` too. The texts are the platform's, with a link to the project's dashboard. A template, a header and a
proxy are refused.

| Part | What a project may set |
| --- | --- |
| `receivers` | At most 5, with 2 of each kind |
| `route` | `receiver`, `groupBy`, `groupWait`, `groupInterval`, `repeatInterval`, `matchers`, and at most 10 `routes` with the same fields |
| `groupBy` | At most 10 labels |
| `matchers` | At most 5 in a route. `=~` and `!~` take texts with a `\|` between them, such as `warning\|critical`, and no other regular expression |
| `groupWait`, `groupInterval`, `repeatInterval` | One number with one unit: `1s` to `99h`, or `1d` to `7d` |

The first of the `routes` that matches takes the alert. To tell two places, give one receiver both.

Unless a route says otherwise, a message comes 30 seconds after the first alert. News of the same group comes after five
minutes, and an alert that still fires is sent again after 12 hours.

A project may have 2 of these objects, unless its limits were raised
(`kubectl describe resourcequota -n <project>`).

### When no message comes

1. Look at the dashboard. If the alert is not there, the rule does not fire.
2. Read the status of the `AlertmanagerConfig`, as above. `Accepted` is `False` when a key is not in the Secret or
   an address there is wrong.
3. Ask for the messages that failed ([how to ask](project-metrics.md#read-them)). The label
   `receiver_name` is `<project>/<object>/<receiver>`:

   ```text
   increase(alertmanager_notifications_failed_total[1h]) > 0
   ```

Those that went out and those that failed together are in `alertmanager_notifications_total`.

## For the platform team

A new cluster lists no receiver, so no alert of a project leaves it. The list is in the cluster's entry, in `holos/clusters.cue` or in your site directory:

```cue
clusters: <cluster>: monitoring: projects: alerts: receivers: {
	webhook: "hooks.example.com": {}
	slack: "hooks.slack.com": {}
	pagerduty: "events.pagerduty.com": {}
	email: "smtp.example.com": {}
}
```

- **Every project may send to each host of the list.** An alert can hold what a project writes in a rule, so list a host as you
  would for the project's data.
- **The network holds it.** The Alertmanager of the projects connects to these hosts, by name and over TLS, and to nothing else. An
  admission rule refuses an object with another host, so that its writer knows why.
- **`port`** is 443, or 587 for email, unless you set it. The mail server has to offer STARTTLS.
- **A Service of a project** can be a webhook, by `<service>.<project>.svc`, with the port and the labels
  of its pods. The message goes through the mesh, and the Service needs no TLS:

  ```cue
  webhook: "alert-receiver.shop.svc": {port: 8080, pods: app: "alert-receiver"}
  ```

- **When you take a host off the list**, messages to it fail. The objects that name it stay, and the next change of one
  is refused.

This list and [the hosts outside the cluster](outside-hosts.md) are two things. That one is about the project's own
apps, and an owner can approve a host there. Here a program that all projects share sends the message, so only you
open a host. A host on one list is not open on the other.

If a project's object stops the configuration of all, the alert `ProjectAlertsConfigRefused` fires. Add the project to
`monitoring.projects.stopped`. Its metrics, rules and receivers then stop.
