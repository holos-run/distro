---
name: maintenance-windows
description: Say when a project's app may be interrupted, as a weekly maintenance window. Use it when a person wants to set, change, read or remove the maintenance window of their app.
---

# Maintenance windows

A maintenance window says on which day and at which hour the app of a project
may be interrupted. It is a `MaintenanceWindow` in the project's namespace. The
cluster writes the same values to a ConfigMap, which the app or a script can
read. Nothing on the cluster acts on a window: this is the platform's example
capability.

## Ask the person first

- The project, when more than one could be meant.
- The day and the hour. Ask for the person's time zone and change the time to
  UTC. The day can change with it.
- How many hours, from 1 to 12.
- A name, such as the app's name, in lower-case letters, digits and hyphens, 40
  characters at most.

Say the window back to the person, in UTC and in their own time, before you make
it.

## Make or change one

With the tools of the cluster's connector, call `CreateCapabilityObject` or
`UpdateCapabilityObject`. With `kubectl`, apply this. Applying it again with
other values changes the window:

```yaml
apiVersion: example.holos.run/v1alpha1
kind: MaintenanceWindow
metadata:
  name: my-app
  namespace: my-project
spec:
  day: Sunday
  startHour: 2
  hours: 2
```

## See that it worked

```bash
kubectl -n my-project get maintenancewindow my-app
```

`State` is `ACTIVE` within a minute. `ConfigMap` names the ConfigMap, whose keys
are `day`, `startHour` and `hours`:

```bash
kubectl -n my-project get configmap maintenance-window-my-app -o yaml
```

If the API server refuses the write, tell the person what it says. It names the
reason and whom to ask. Do not try another project.

## Delete one

Ask the person before you delete it. The ConfigMap goes with it, so an app that
reads the ConfigMap must not need it any more.

```bash
kubectl -n my-project delete maintenancewindow my-app
```
