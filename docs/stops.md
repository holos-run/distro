---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Stops

This page is for a platform engineer. It says how to stop an agent, an app or everything
in a project, who can lift a stop, and where the cluster keeps the stops. It is part of the
Agents_With_Kagent planning project.

What is stopped is paused. It keeps its data, its conversations and its settings, and goes
on where it was when the stop is lifted. A stop names an app by its kind and name, and not
one object: when somebody deletes the app and makes it again, it is still stopped.

**Nothing obeys a stop yet.** The cluster holds the list. The controllers that run agents
and apps get the pause in later items of the project, each with its kind in `Stops.kinds`
([components/stops.cue](../holos/components/stops.cue)). Until then the console offers no
stop, the broker takes none, and a stop in Git fails the render with a message that says
so.

## The two lists

What is on either list is stopped.

| | In the console | In Git |
|---|---|---|
| Who stops | An owner of the project, or the platform team | The platform team |
| Who lifts | The one of the two who made the stop. The platform team also lifts an owner's | The platform team, by a commit |
| Where the cluster has it | The annotation `holos.run/stops` of the project's namespace | The ConfigMap `holos-stops` in `holos-broker`, key `stops.json` |
| Use it | When it has to happen now | When the console is down, or when the stop has to stay |

An owner and the platform team can each stop the same app. It runs again once neither stop
is left. The broker refuses an owner's lift of a stop of the platform team, as the console
does. A project has at most 50 stops of apps by its owners and 50 by the platform team. A
stop of everything in the project always fits.

A cluster keeps both lists when the console, or Git, cannot be reached. A record of the
console that leaves a stop out does not lift it.

## Stop something in Git

1. Add an entry to `stops.projects` of the cluster in `holos/clusters.cue`, under the name
   of the project. It does not matter if Git or the console claimed the project.

   ```cue
   stops: projects: shop: [{
       kind:   "Agent"
       name:   "answers"
       person: "ann"
       reason: "It sends each question to two providers."
       time:   "2026-12-25T18:00:00Z"
   }]
   ```

   `kind: "Project"` with the project's own name stops everything in it. `person` is a name
   or a GitHub login. An email fails the render, since many people read this repository. The
   people of the project read the whole entry when they meet the stop, so write a reason
   that helps them.

2. Render, commit and merge it, as any other change. The stop holds once Argo CD synced the
   ConfigMap.

To lift the stop, delete the entry. Nobody can lift it in the console.

## See what is stopped

The stops of the console, in a project named `demo`:

```bash
kubectl get namespace demo -o jsonpath='{.metadata.annotations.holos\.run/stops}'
```

The stops in Git:

```bash
kubectl -n holos-broker get configmap holos-stops -o jsonpath='{.data.stops\.json}'
```

The policy `holos-broker-enabled-capabilities` lets the broker and KRO alone change the
annotation. Your own `kubectl` is refused too.

## The log

The broker's log has a line for each stop that is made, lifted or refused, on both lists:

```bash
kubectl -n holos-broker logs statefulset/holos-broker | grep holos.stop
```

| Field | What it has |
|---|---|
| `event.name` | `stop.made`, `stop.lifted` or `stop.refused`. `stop.held` is a stop in Git that is in force when the broker starts |
| `holos.project` | The project |
| `client.service.kind`, `client.service.name` | The agent or app. For everything in the project the kind is `Project`, and there is no name |
| `holos.stop.source` | `console` or `git` |
| `holos.stop.by` | `owner` or `platform-team` |
| `holos.stop.reason`, `holos.stop.time` | Why and when |
| `holos.approver` | The ID in the console of the person, never their email. A line about Git has none: Git says who |
| `reason` | Why a refused one is refused |

## For a controller that obeys

A controller reads both lists with the Go package `github.com/holos-run/api/stops`, so that
all of them agree. `Reader.Stopped` says if an app is stopped, by whom and why, in words for
the people of the project. It keeps its last answer when the cluster cannot be read, and
returns an error until it has read both lists once: start nothing then.

Its ServiceAccount needs to list and watch the namespaces, and to get, list and watch the
ConfigMap `holos-stops`. Its package adds each kind that it obeys to `Stops.kinds`, on a
cluster that pins a version that does. The broker then tells the console that the cluster
takes stops of that kind.

This needs holos-broker 0.32.0 or later. A cluster that goes back to an older broker
keeps both lists and their guard, so no stop is lifted, and nobody can change a project's
list until the newer broker is back.

A cluster that takes the broker away keeps each project's list, and loses the list in Git and
the guard, which are parts of the broker's package. Do not take the broker away from a cluster
that has stops: a controller that starts then knows of no list in Git, and starts nothing.
